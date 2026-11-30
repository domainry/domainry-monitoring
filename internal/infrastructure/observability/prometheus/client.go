// Package prometheus implements Domainry Monitor's fixed PromQL catalog. It
// intentionally exposes no arbitrary-query method to HTTP handlers.
package prometheus

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

const (
	defaultTimeout          = 8 * time.Second
	defaultMaxResponseBytes = int64(4 << 20)
	maximumRange            = 24 * time.Hour
	maximumSeries           = 2000
)

var queryCatalog = map[monitoring.MetricQueryKey]string{
	// Every configured target remains visible to Monitor. Optional means "do
	// not page when absent"; it must never mean "hide missing telemetry and
	// report the collection pipeline healthy".
	monitoring.MetricTargetHealth:                `up{job="domainry-targets"}`,
	monitoring.MetricMonitoringBackendHealth:     `up{job=~"prometheus|alertmanager|tempo|loki|otel-collector|alloy|grafana"}`,
	monitoring.MetricProcessCapacityCurrent:      `domainry_runtime_capacity_in_flight{dimension="process"}`,
	monitoring.MetricProcessCapacityLimit:        `domainry_runtime_capacity_limit{dimension="process"}`,
	monitoring.MetricProcessCapacityHeadroom:     `domainry:runtime_process_capacity_headroom`,
	monitoring.MetricProcessCapacityUtilization:  `domainry:runtime_process_capacity_utilization_ratio`,
	monitoring.MetricDatabasePoolCurrent:         `domainry_runtime_db_pool_connections{state="in_use"}`,
	monitoring.MetricDatabasePoolLimit:           `domainry_runtime_db_pool_connections{state="max_open"}`,
	monitoring.MetricDatabasePoolHeadroom:        `domainry:runtime_db_pool_headroom`,
	monitoring.MetricDatabasePoolUtilization:     `domainry:runtime_db_pool_utilization_ratio`,
	monitoring.MetricOwnerCapacityAvailability:   restoreSourceOwner(`domainry_owner_signal_availability{kind="capacity"}`),
	monitoring.MetricOwnerCapacityCurrent:        restoreSourceOwner(`domainry_owner_capacity_current`),
	monitoring.MetricOwnerCapacityLimit:          restoreSourceOwner(`domainry_owner_capacity_limit`),
	monitoring.MetricOwnerCapacityEffectiveLimit: restoreSourceOwner(`domainry_owner_capacity_effective_limit`),
	monitoring.MetricOwnerCapacityHeadroom:       restoreSourceOwner(`domainry_owner_capacity_headroom`),
	monitoring.MetricOwnerCapacityUtilization:    restoreSourceOwner(`domainry_owner_capacity_utilization_ratio`),
	monitoring.MetricOwnerCapacityArrivalRate:    restoreSourceOwner(`domainry_owner_capacity_arrival_rate`),
	monitoring.MetricOwnerCapacityCompletionRate: restoreSourceOwner(`domainry_owner_capacity_completion_rate`),
	monitoring.MetricOwnerCapacityBacklog:        restoreSourceOwner(`domainry_owner_capacity_backlog`),
	monitoring.MetricOwnerCapacityOldestAge:      restoreSourceOwner(`domainry_owner_capacity_oldest_age_seconds`),
	monitoring.MetricOwnerCapacityWaitRate:       restoreSourceOwner(`rate(domainry_owner_capacity_wait_total[5m])`),
	monitoring.MetricOwnerCapacityWaitTimeRate:   restoreSourceOwner(`rate(domainry_owner_capacity_wait_duration_seconds_total[5m])`),
	monitoring.MetricOwnerCapacityGrowthRate:     restoreSourceOwner(`clamp_min(deriv(domainry_owner_capacity_current{key=~".*(storage|disk|artifact).*"}[6h]), 0)`),
	monitoring.MetricOwnerCapacityDrainETA:       restoreSourceOwner(`domainry_owner_capacity_drain_eta_seconds`),
	monitoring.MetricOwnerCapacityExhaustionETA:  restoreSourceOwner(`domainry_owner_capacity_exhaustion_eta_seconds`),
	// Target discovery labels the process owner (for example runtime). When a
	// module exports its own source-owned owner label Prometheus preserves that
	// value as exported_owner. Restore it before aggregating capabilities so a
	// Report control can never be presented as a Runtime control.
	monitoring.MetricOwnerControlInfo: `max by (owner,module,key,label,effect,risk,permission,service_name) (label_replace(domainry_owner_control_info == 1, "owner", "$1", "exported_owner", "(.+)"))`,
	monitoring.MetricRequestErrorRatio: `sum by (service_name) (rate(domainry_runtime_http_requests_total{status_class="5xx"}[5m]))
      / clamp_min(sum by (service_name) (rate(domainry_runtime_http_requests_total[5m])), 0.001)`,
	monitoring.MetricRequestLatencyP95: `histogram_quantile(0.95,
      sum by (service_name, le) (rate(domainry_runtime_http_request_duration_seconds_bucket[5m])))`,
	monitoring.MetricQueueAvailability:   restoreSourceOwner(`domainry_owner_signal_availability{kind="queue"}`),
	monitoring.MetricQueueState:          restoreSourceOwner(`domainry_owner_queue_state`),
	monitoring.MetricQueueDepth:          restoreSourceOwner(`domainry_owner_queue_depth`),
	monitoring.MetricQueueOldestAge:      restoreSourceOwner(`domainry_owner_queue_oldest_age_seconds`),
	monitoring.MetricQueueArrivalRate:    restoreSourceOwner(`domainry_owner_queue_arrival_rate`),
	monitoring.MetricQueueCompletionRate: restoreSourceOwner(`domainry_owner_queue_completion_rate`),
	monitoring.MetricQueueDrainETA:       restoreSourceOwner(`domainry_owner_queue_drain_eta_seconds`),
}

func restoreSourceOwner(query string) string {
	return `label_replace(` + query + `, "owner", "$1", "exported_owner", "(.+)")`
}

type Config struct {
	Endpoint         string
	Timeout          time.Duration
	MaxResponseBytes int64
	HTTPClient       *http.Client
}

type Client struct {
	endpoint         string
	timeout          time.Duration
	maxResponseBytes int64
	httpClient       *http.Client
}

func NewClient(config Config) (*Client, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(config.Endpoint), "/")
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, errors.New("Prometheus endpoint is invalid")
	}
	if parsed.Scheme == "http" && !internalHTTPHost(parsed.Hostname()) {
		return nil, errors.New("Prometheus HTTP endpoint must be loopback or internal DNS")
	}
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	maxResponseBytes := config.MaxResponseBytes
	if maxResponseBytes <= 0 {
		maxResponseBytes = defaultMaxResponseBytes
	}
	httpClient := config.HTTPClient
	if httpClient == nil {
		httpClient = &http.Client{Timeout: timeout}
	}
	return &Client{endpoint: endpoint, timeout: timeout, maxResponseBytes: maxResponseBytes, httpClient: httpClient}, nil
}

func (client *Client) Instant(ctx context.Context, key monitoring.MetricQueryKey, at time.Time) (monitoring.InstantMetricResult, error) {
	query, found := queryCatalog[key]
	if !found {
		return monitoring.InstantMetricResult{}, errors.New("Prometheus query key is unsupported")
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	values := url.Values{"query": []string{query}, "time": []string{formatTimestamp(at)}}
	var response apiResponse
	if err := client.get(ctx, "/api/v1/query?"+values.Encode(), &response); err != nil {
		return monitoring.InstantMetricResult{}, fmt.Errorf("query Prometheus metric %s: %w", key, err)
	}
	result := monitoring.InstantMetricResult{QueryKey: key, Availability: monitoring.SignalUnknown, Samples: []monitoring.MetricSample{}}
	if response.Status != "success" || response.Data.ResultType != "vector" {
		return result, errors.New("Prometheus instant response is invalid")
	}
	for _, series := range response.Data.Result {
		point, ok := decodePoint(series.Value)
		if !ok || len(result.Samples) >= maximumSeries {
			continue
		}
		result.Samples = append(result.Samples, monitoring.MetricSample{Labels: boundedLabels(series.Metric), ObservedAt: point.ObservedAt, Value: point.Value})
	}
	if len(result.Samples) > 0 {
		result.Availability = monitoring.SignalAvailable
	}
	sort.Slice(result.Samples, func(left, right int) bool {
		return labelIdentity(result.Samples[left].Labels) < labelIdentity(result.Samples[right].Labels)
	})
	return result, nil
}

func (client *Client) Range(ctx context.Context, key monitoring.MetricQueryKey, start, end time.Time, step time.Duration) (monitoring.RangeMetricResult, error) {
	query, found := queryCatalog[key]
	if !found {
		return monitoring.RangeMetricResult{}, errors.New("Prometheus query key is unsupported")
	}
	if start.IsZero() || end.IsZero() || !end.After(start) || end.Sub(start) > maximumRange || step < time.Second || int(end.Sub(start)/step) > 2000 {
		return monitoring.RangeMetricResult{}, errors.New("Prometheus query range is invalid")
	}
	values := url.Values{
		"query": []string{query}, "start": []string{formatTimestamp(start)}, "end": []string{formatTimestamp(end)}, "step": []string{strconv.FormatFloat(step.Seconds(), 'f', -1, 64)},
	}
	var response apiResponse
	if err := client.get(ctx, "/api/v1/query_range?"+values.Encode(), &response); err != nil {
		return monitoring.RangeMetricResult{}, fmt.Errorf("query Prometheus range %s: %w", key, err)
	}
	result := monitoring.RangeMetricResult{QueryKey: key, Availability: monitoring.SignalUnknown, Series: []monitoring.MetricSeries{}}
	if response.Status != "success" || response.Data.ResultType != "matrix" {
		return result, errors.New("Prometheus range response is invalid")
	}
	for _, rawSeries := range response.Data.Result {
		if len(result.Series) >= maximumSeries {
			break
		}
		series := monitoring.MetricSeries{Labels: boundedLabels(rawSeries.Metric), Samples: make([]monitoring.MetricPoint, 0, len(rawSeries.Values))}
		for _, rawPoint := range rawSeries.Values {
			if point, ok := decodePoint(rawPoint); ok {
				series.Samples = append(series.Samples, point)
			}
		}
		if len(series.Samples) > 0 {
			result.Series = append(result.Series, series)
		}
	}
	if len(result.Series) > 0 {
		result.Availability = monitoring.SignalAvailable
	}
	sort.Slice(result.Series, func(left, right int) bool {
		return labelIdentity(result.Series[left].Labels) < labelIdentity(result.Series[right].Labels)
	})
	return result, nil
}

func (client *Client) get(ctx context.Context, path string, output any) error {
	requestContext, cancel := context.WithTimeout(ctx, client.timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestContext, http.MethodGet, client.endpoint+path, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.httpClient.Do(request)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("unexpected status %d", response.StatusCode)
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, client.maxResponseBytes+1))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if int64(len(payload)) > client.maxResponseBytes {
		return fmt.Errorf("response exceeds %d bytes", client.maxResponseBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	if err := decoder.Decode(output); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return errors.New("decode response: trailing JSON value")
	}
	return nil
}

type apiResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string      `json:"resultType"`
		Result     []apiSeries `json:"result"`
	} `json:"data"`
}

type apiSeries struct {
	Metric map[string]string   `json:"metric"`
	Value  []json.RawMessage   `json:"value"`
	Values [][]json.RawMessage `json:"values"`
}

func decodePoint(raw []json.RawMessage) (monitoring.MetricPoint, bool) {
	if len(raw) != 2 {
		return monitoring.MetricPoint{}, false
	}
	var timestamp json.Number
	decoder := json.NewDecoder(bytes.NewReader(raw[0]))
	decoder.UseNumber()
	if decoder.Decode(&timestamp) != nil {
		return monitoring.MetricPoint{}, false
	}
	seconds, err := strconv.ParseFloat(timestamp.String(), 64)
	if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds <= 0 {
		return monitoring.MetricPoint{}, false
	}
	var encoded string
	if json.Unmarshal(raw[1], &encoded) != nil {
		return monitoring.MetricPoint{}, false
	}
	value, err := strconv.ParseFloat(encoded, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return monitoring.MetricPoint{}, false
	}
	secondsWhole, fraction := math.Modf(seconds)
	return monitoring.MetricPoint{ObservedAt: time.Unix(int64(secondsWhole), int64(fraction*float64(time.Second))).UTC(), Value: value}, true
}

func boundedLabels(labels map[string]string) map[string]string {
	result := make(map[string]string, len(labels))
	count := 0
	for key, value := range labels {
		if count >= 32 || len(key) > 128 || len(value) > 512 || strings.ContainsAny(key+value, "\r\n") {
			continue
		}
		result[key] = value
		count++
	}
	return result
}

func labelIdentity(labels map[string]string) string {
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var identity strings.Builder
	for _, key := range keys {
		identity.WriteString(key)
		identity.WriteByte('=')
		identity.WriteString(labels[key])
		identity.WriteByte(0)
	}
	return identity.String()
}

func formatTimestamp(value time.Time) string {
	return strconv.FormatFloat(float64(value.UTC().UnixNano())/float64(time.Second), 'f', 3, 64)
}

func internalHTTPHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || (!strings.Contains(host, ".") && !strings.Contains(host, ":"))
}
