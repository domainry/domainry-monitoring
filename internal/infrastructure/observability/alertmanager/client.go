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

const maintenanceCreatedBy = "domainry-monitor"

func (client *Client) Ensure(ctx context.Context, window monitoring.MaintenanceWindow) (string, error) {
	comment := "domainry-monitor maintenance/" + window.ID
	existing, err := client.silences(ctx)
	if err != nil {
		return "", err
	}
	wanted := maintenanceMatchers(window.Scope)
	for _, silence := range existing {
		if silence.Comment == comment && silence.CreatedBy == maintenanceCreatedBy && sameMatchers(silence.Matchers, wanted) && silence.Status.State != "expired" {
			return silence.ID, nil
		}
	}
	payload := struct {
		Matchers  []wireMatcher `json:"matchers"`
		StartsAt  time.Time     `json:"startsAt"`
		EndsAt    time.Time     `json:"endsAt"`
		CreatedBy string        `json:"createdBy"`
		Comment   string        `json:"comment"`
	}{wanted, window.StartsAt.UTC(), window.EndsAt.UTC(), maintenanceCreatedBy, comment}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	responsePayload, status, err := client.request(ctx, http.MethodPost, "/api/v2/silences", encoded)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("create Alertmanager silence: unexpected status %d", status)
	}
	var result struct {
		SilenceID string `json:"silenceID"`
	}
	if err = decodeOne(responsePayload, &result); err != nil || strings.TrimSpace(result.SilenceID) == "" || len(result.SilenceID) > 256 {
		return "", errors.New("create Alertmanager silence: invalid response")
	}
	return result.SilenceID, nil
}

func (client *Client) Delete(ctx context.Context, silenceID string) error {
	silenceID = strings.TrimSpace(silenceID)
	if silenceID == "" || len(silenceID) > 256 || strings.ContainsAny(silenceID, "/?#\\\r\n") {
		return errors.New("Alertmanager silence ID is invalid")
	}
	_, status, err := client.request(ctx, http.MethodDelete, "/api/v2/silence/"+url.PathEscape(silenceID), nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK && status != http.StatusNotFound {
		return fmt.Errorf("delete Alertmanager silence: unexpected status %d", status)
	}
	return nil
}

type wireMatcher struct {
	Name    string `json:"name"`
	Value   string `json:"value"`
	IsRegex bool   `json:"isRegex"`
	IsEqual bool   `json:"isEqual"`
}

type wireSilence struct {
	ID        string        `json:"id"`
	Matchers  []wireMatcher `json:"matchers"`
	CreatedBy string        `json:"createdBy"`
	Comment   string        `json:"comment"`
	Status    struct {
		State string `json:"state"`
	} `json:"status"`
}

func (client *Client) silences(ctx context.Context) ([]wireSilence, error) {
	payload, status, err := client.request(ctx, http.MethodGet, "/api/v2/silences", nil)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("query Alertmanager silences: unexpected status %d", status)
	}
	var result []wireSilence
	if err = decodeOne(payload, &result); err != nil {
		return nil, fmt.Errorf("decode Alertmanager silences: %w", err)
	}
	return result, nil
}

func (client *Client) request(ctx context.Context, method, path string, body []byte) ([]byte, int, error) {
	requestContext, cancel := context.WithTimeout(ctx, client.timeout)
	defer cancel()
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	request, err := http.NewRequestWithContext(requestContext, method, client.endpoint+path, reader)
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := client.httpClient.Do(request)
	if err != nil {
		return nil, 0, fmt.Errorf("call Alertmanager: %w", err)
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, client.maxResponseBytes+1))
	if err != nil {
		return nil, 0, fmt.Errorf("read Alertmanager response: %w", err)
	}
	if int64(len(payload)) > client.maxResponseBytes {
		return nil, 0, fmt.Errorf("Alertmanager response exceeds %d bytes", client.maxResponseBytes)
	}
	return payload, response.StatusCode, nil
}

func maintenanceMatchers(scope monitoring.MaintenanceScope) []wireMatcher {
	result := []wireMatcher{{Name: "owner", Value: scope.Owner, IsEqual: true}}
	if scope.Service != "" {
		result = append(result, wireMatcher{Name: "service_name", Value: scope.Service, IsEqual: true})
	}
	if scope.AlertName != "" {
		result = append(result, wireMatcher{Name: "alertname", Value: scope.AlertName, IsEqual: true})
	}
	sort.Slice(result, func(left, right int) bool { return result[left].Name < result[right].Name })
	return result
}

func sameMatchers(left, right []wireMatcher) bool {
	if len(left) != len(right) {
		return false
	}
	left = append([]wireMatcher(nil), left...)
	sort.Slice(left, func(a, b int) bool { return left[a].Name < left[b].Name })
	for index := range left {
		if left[index] != right[index] {
			return false
		}
	}
	return true
}

func decodeOne(payload []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	if err := decoder.Decode(target); err != nil {
		return err
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return errors.New("trailing JSON value")
	}
	return nil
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
