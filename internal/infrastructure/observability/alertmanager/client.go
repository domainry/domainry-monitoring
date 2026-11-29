package alertmanager

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

const defaultMaxResponseBytes = int64(2 << 20)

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
		return nil, errors.New("Alertmanager endpoint is invalid")
	}
	if parsed.Scheme == "http" && !internalHTTPHost(parsed.Hostname()) {
		return nil, errors.New("Alertmanager HTTP endpoint must be loopback or internal DNS")
	}
	timeout := config.Timeout
	if timeout <= 0 {
		timeout = 8 * time.Second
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

func (client *Client) Active(ctx context.Context) ([]monitoring.AlertView, error) {
	values := url.Values{"active": []string{"true"}, "silenced": []string{"true"}, "inhibited": []string{"true"}, "unprocessed": []string{"true"}}
	requestContext, cancel := context.WithTimeout(ctx, client.timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestContext, http.MethodGet, client.endpoint+"/api/v2/alerts?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("query Alertmanager: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("query Alertmanager: unexpected status %d", response.StatusCode)
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, client.maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read Alertmanager response: %w", err)
	}
	if int64(len(payload)) > client.maxResponseBytes {
		return nil, fmt.Errorf("Alertmanager response exceeds %d bytes", client.maxResponseBytes)
	}
	var alerts []wireAlert
	decoder := json.NewDecoder(bytes.NewReader(payload))
	if err := decoder.Decode(&alerts); err != nil {
		return nil, fmt.Errorf("decode Alertmanager response: %w", err)
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return nil, errors.New("decode Alertmanager response: trailing JSON value")
	}
	result := make([]monitoring.AlertView, 0, len(alerts))
	for _, alert := range alerts {
		name := bounded(alert.Labels["alertname"], 128)
		if name == "" || alert.StartsAt.IsZero() {
			continue
		}
		state := monitoring.AlertStateFiring
		if len(alert.Status.SilencedBy) > 0 || len(alert.Status.InhibitedBy) > 0 || alert.Status.State == "suppressed" {
			state = monitoring.AlertStateSuppressed
		}
		if !alert.EndsAt.IsZero() && alert.EndsAt.Before(time.Now().UTC()) {
			state = monitoring.AlertStateResolved
		}
		result = append(result, monitoring.AlertView{
			Fingerprint: bounded(alert.Fingerprint, 128), Name: name, State: state,
			Severity: bounded(alert.Labels["severity"], 32), Owner: bounded(alert.Labels["owner"], 128), Service: bounded(alert.Labels["service_name"], 128),
			Summary: bounded(alert.Annotations["summary"], 512), Description: bounded(alert.Annotations["description"], 2048),
			RunbookURL: boundedURL(alert.Annotations["runbook_url"]), DashboardURL: boundedURL(alert.Annotations["dashboard_url"]),
			StartedAt: alert.StartsAt.UTC(), EndedAt: alert.EndsAt.UTC(), Labels: boundedLabels(alert.Labels),
		})
	}
	sort.Slice(result, func(left, right int) bool {
		if result[left].StartedAt.Equal(result[right].StartedAt) {
			return result[left].Fingerprint < result[right].Fingerprint
		}
		return result[left].StartedAt.After(result[right].StartedAt)
	})
	return result, nil
}

type wireAlert struct {
	Annotations map[string]string `json:"annotations"`
	Labels      map[string]string `json:"labels"`
	StartsAt    time.Time         `json:"startsAt"`
	EndsAt      time.Time         `json:"endsAt"`
	Fingerprint string            `json:"fingerprint"`
	Status      struct {
		State       string   `json:"state"`
		SilencedBy  []string `json:"silencedBy"`
		InhibitedBy []string `json:"inhibitedBy"`
	} `json:"status"`
}

func boundedLabels(labels map[string]string) map[string]string {
	result := map[string]string{}
	for key, value := range labels {
		if len(result) >= 32 || len(key) > 128 || len(value) > 512 || strings.ContainsAny(key+value, "\r\n") {
			continue
		}
		result[key] = value
	}
	return result
}

func bounded(value string, limit int) string {
	value = strings.TrimSpace(value)
	if len(value) > limit {
		value = value[:limit]
	}
	return value
}

func boundedURL(value string) string {
	value = bounded(value, 1024)
	if value == "" {
		return ""
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.User != nil || (parsed.IsAbs() && parsed.Scheme != "https") || (!parsed.IsAbs() && !strings.HasPrefix(parsed.Path, "/") && !strings.HasPrefix(parsed.Path, "docs/")) {
		return ""
	}
	return value
}

func internalHTTPHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || (!strings.Contains(host, ".") && !strings.Contains(host, ":"))
}
