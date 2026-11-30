package loki

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

const defaultMaxResponseBytes = int64(4 << 20)

var traceIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)
var bearerPattern = regexp.MustCompile(`(?i)(bearer\s+)[a-z0-9._~+/=-]+`)

var safeTraceLogLabels = [...]string{
	"service_name",
	"deployment_environment",
	"detected_level",
	"level",
	"log_type",
	"owner",
	"module",
	"route",
	"method",
	"status",
	"outcome",
	"error_kind",
	"error_code",
	"operation",
	"span_kind",
	"__tenant_id__",
}

type Config struct {
	Endpoint         string
	Tenant           string
	Timeout          time.Duration
	MaxResponseBytes int64
	HTTPClient       *http.Client
}

type Client struct {
	endpoint         string
	tenant           string
	timeout          time.Duration
	maxResponseBytes int64
	httpClient       *http.Client
}

func NewClient(config Config) (*Client, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(config.Endpoint), "/")
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
		return nil, errors.New("Loki endpoint is invalid")
	}
	if parsed.Scheme == "http" && !internalHTTPHost(parsed.Hostname()) {
		return nil, errors.New("Loki HTTP endpoint must be loopback or internal DNS")
	}
	tenant := strings.TrimSpace(config.Tenant)
	if tenant == "" || len(tenant) > 128 || strings.ContainsAny(tenant, "\r\n") {
		return nil, errors.New("Loki tenant is invalid")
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
	return &Client{endpoint: endpoint, tenant: tenant, timeout: timeout, maxResponseBytes: maxResponseBytes, httpClient: httpClient}, nil
}

func (client *Client) TraceLogs(ctx context.Context, traceID string, start, end time.Time, limit int) ([]monitoring.TraceLog, error) {
	traceID = strings.ToLower(strings.TrimSpace(traceID))
	if !traceIDPattern.MatchString(traceID) {
		return nil, errors.New("trace ID is invalid")
	}
	if start.IsZero() || end.IsZero() || !end.After(start) || end.Sub(start) > time.Hour || limit < 1 || limit > 1000 {
		return nil, errors.New("trace log query bounds are invalid")
	}
	query := `{deployment_environment="local"} | json | trace_id="` + traceID + `"`
	values := url.Values{
		"query": []string{query}, "start": []string{strconv.FormatInt(start.UTC().UnixNano(), 10)}, "end": []string{strconv.FormatInt(end.UTC().UnixNano(), 10)},
		"limit": []string{strconv.Itoa(limit)}, "direction": []string{"forward"},
	}
	requestContext, cancel := context.WithTimeout(ctx, client.timeout)
	defer cancel()
	request, err := http.NewRequestWithContext(requestContext, http.MethodGet, client.endpoint+"/loki/api/v1/query_range?"+values.Encode(), nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("X-Scope-OrgID", client.tenant)
	response, err := client.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("query Loki: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("query Loki: unexpected status %d", response.StatusCode)
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, client.maxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read Loki response: %w", err)
	}
	if int64(len(payload)) > client.maxResponseBytes {
		return nil, fmt.Errorf("Loki response exceeds %d bytes", client.maxResponseBytes)
	}
	var result wireResponse
	decoder := json.NewDecoder(bytes.NewReader(payload))
	if err := decoder.Decode(&result); err != nil {
		return nil, fmt.Errorf("decode Loki response: %w", err)
	}
	if decoder.Decode(&struct{}{}) != io.EOF || result.Status != "success" || result.Data.ResultType != "streams" {
		return nil, errors.New("Loki response is invalid")
	}
	logs := make([]monitoring.TraceLog, 0)
	for _, stream := range result.Data.Result {
		labels := boundedLabels(stream.Stream)
		for _, value := range stream.Values {
			if len(value) != 2 || len(logs) >= limit {
				continue
			}
			nanoseconds, err := strconv.ParseInt(value[0], 10, 64)
			if err != nil || nanoseconds <= 0 {
				continue
			}
			line := redactLogLine(strings.TrimSpace(value[1]))
			if len(line) > 16<<10 {
				line = line[:16<<10]
			}
			logs = append(logs, monitoring.TraceLog{Timestamp: time.Unix(0, nanoseconds).UTC(), Service: labels["service_name"], Line: line, Labels: labels})
		}
	}
	sort.Slice(logs, func(left, right int) bool { return logs[left].Timestamp.Before(logs[right].Timestamp) })
	return logs, nil
}

func redactLogLine(line string) string {
	var payload any
	if json.Unmarshal([]byte(line), &payload) == nil {
		redactJSON(payload)
		if encoded, err := json.Marshal(payload); err == nil {
			return string(encoded)
		}
	}
	return bearerPattern.ReplaceAllString(line, "${1}[REDACTED]")
}

func redactJSON(value any) {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			lower := strings.ToLower(key)
			if strings.Contains(lower, "authorization") || strings.Contains(lower, "cookie") || strings.Contains(lower, "credential") || strings.Contains(lower, "password") || strings.Contains(lower, "secret") || strings.Contains(lower, "token") {
				typed[key] = "[REDACTED]"
				continue
			}
			redactJSON(item)
		}
	case []any:
		for _, item := range typed {
			redactJSON(item)
		}
	}
}

type wireResponse struct {
	Status string `json:"status"`
	Data   struct {
		ResultType string `json:"resultType"`
		Result     []struct {
			Stream map[string]string `json:"stream"`
			Values [][]string        `json:"values"`
		} `json:"result"`
	} `json:"data"`
}

func boundedLabels(labels map[string]string) map[string]string {
	result := map[string]string{}
	for _, key := range safeTraceLogLabels {
		value, exists := labels[key]
		if !exists || len(value) > 512 || strings.ContainsAny(value, "\r\n") {
			continue
		}
		result[key] = value
	}
	return result
}

func internalHTTPHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || (!strings.Contains(host, ".") && !strings.Contains(host, ":"))
}
