// Package tempo provides the only Tempo query boundary used by Domainry
// Monitor. User input is compiled from typed filters into fixed TraceQL and raw
// Tempo JSON is projected into stable application models.
package tempo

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

const (
	defaultTimeout          = 10 * time.Second
	defaultMaxResponseBytes = int64(16 << 20)
	maximumSearchWindow     = 24 * time.Hour
	maximumSearchLimit      = 200
	// Domainry Monitor is an execution product, not a raw telemetry browser.
	// Keep fixed operational probes and ownerless infrastructure polling out of
	// the default list; Grafana Tempo remains available for expert raw queries.
	businessTracePredicate = `((span.http.route != nil && span.http.route != "/metrics" && span.http.route != "/live" && span.http.route != "/ready") || span.domainry.owner != nil)`
)

var (
	traceIDPattern = regexp.MustCompile(`^[a-f0-9]{16,32}$`)
	stableValue    = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/-]{0,127}$`)
)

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
		return nil, errors.New("Tempo endpoint is invalid")
	}
	if parsed.Scheme == "http" && !internalHTTPHost(parsed.Hostname()) {
		return nil, errors.New("Tempo HTTP endpoint must be loopback or internal DNS")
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

func (client *Client) Search(ctx context.Context, search monitoring.TraceSearch) (monitoring.TraceSearchResult, error) {
	query, err := compileSearch(search)
	if err != nil {
		return monitoring.TraceSearchResult{}, err
	}
	values := url.Values{}
	values.Set("q", query)
	values.Set("start", strconv.FormatInt(search.Start.UTC().Unix(), 10))
	values.Set("end", strconv.FormatInt(search.End.UTC().Unix(), 10))
	values.Set("limit", strconv.Itoa(search.Limit))
	var response searchResponse
	if err := client.get(ctx, "/api/search?"+values.Encode(), &response); err != nil {
		return monitoring.TraceSearchResult{}, fmt.Errorf("search Tempo traces: %w", err)
	}
	result := monitoring.TraceSearchResult{
		Traces: make([]monitoring.TraceSummary, 0, len(response.Traces)), InspectedBytes: parseInt64(response.Metrics.InspectedBytes),
	}
	if response.Metrics.InspectedTraces != nil && *response.Metrics.InspectedTraces >= 0 {
		result.InspectedTrace = *response.Metrics.InspectedTraces
		result.InspectedKnown = true
	}
	for _, trace := range response.Traces {
		startedNano := parseInt64(trace.StartTimeUnixNano)
		if !traceIDPattern.MatchString(strings.ToLower(trace.TraceID)) || startedNano <= 0 || (trace.DurationMillis != nil && *trace.DurationMillis < 0) {
			continue
		}
		owner, module, executionID, threadID := searchMetadata(trace)
		summary := monitoring.TraceSummary{
			TraceID: strings.ToLower(trace.TraceID), RootService: boundedText(trace.RootServiceName, 128), RootName: boundedText(trace.RootTraceName, 256),
			Owner: owner, Module: module, OwnerExecutionID: executionID, ThreadID: threadID,
			StartedAt: time.Unix(0, startedNano).UTC(), Status: searchStatus(trace),
		}
		if search.Status == monitoring.TraceStatusOK || search.Status == monitoring.TraceStatusError {
			summary.Status = search.Status
		}
		if trace.DurationMillis != nil {
			summary.DurationMillis = *trace.DurationMillis
			summary.DurationKnown = true
		}
		result.Traces = append(result.Traces, summary)
	}
	sort.Slice(result.Traces, func(left, right int) bool { return result.Traces[left].StartedAt.After(result.Traces[right].StartedAt) })
	return result, nil
}

func searchMetadata(trace searchTrace) (owner, module, executionID, threadID string) {
	for _, spanSet := range trace.SpanSets {
		for _, span := range spanSet.Spans {
			attributes := allowedAttributes(span.Attributes)
			if owner == "" {
				owner = boundedText(stringValue(attributes["domainry.owner"]), 128)
			}
			if module == "" {
				module = boundedText(stringValue(attributes["domainry.module"]), 128)
			}
			if executionID == "" {
				executionID = boundedText(stringValue(attributes["domainry.execution_id"]), 128)
			}
			if threadID == "" {
				threadID = boundedText(stringValue(attributes["domainry.thread_id"]), 128)
			}
		}
	}
	return owner, module, executionID, threadID
}

func (client *Client) Trace(ctx context.Context, traceID string, start, end time.Time) (monitoring.ExecutionTrace, error) {
	traceID = strings.ToLower(strings.TrimSpace(traceID))
	if !traceIDPattern.MatchString(traceID) {
		return monitoring.ExecutionTrace{}, errors.New("trace ID is invalid")
	}
	if start.IsZero() != end.IsZero() || (!start.IsZero() && (!end.After(start) || end.Sub(start) > maximumSearchWindow)) {
		return monitoring.ExecutionTrace{}, errors.New("trace lookup window is invalid")
	}
	values := url.Values{}
	if !start.IsZero() {
		values.Set("start", strconv.FormatInt(start.UTC().Unix(), 10))
		values.Set("end", strconv.FormatInt(end.UTC().Unix(), 10))
	}
	path := "/api/traces/" + traceID
	if encoded := values.Encode(); encoded != "" {
		path += "?" + encoded
	}
	var response traceResponse
	if err := client.get(ctx, path, &response); err != nil {
		return monitoring.ExecutionTrace{}, fmt.Errorf("read Tempo trace: %w", err)
	}
	return projectTrace(traceID, response)
}

func compileSearch(search monitoring.TraceSearch) (string, error) {
	if search.Start.IsZero() || search.End.IsZero() || !search.End.After(search.Start) || search.End.Sub(search.Start) > maximumSearchWindow {
		return "", errors.New("trace search window must be positive and at most 24 hours")
	}
	if search.Limit < 1 || search.Limit > maximumSearchLimit {
		return "", fmt.Errorf("trace search limit must be between 1 and %d", maximumSearchLimit)
	}
	// TraceQL conditions inside one pair of braces must all match the same
	// span. The catalog predicate normally matches the HTTP boundary while
	// owner, model, tool, and use-case filters match inner spans. Keep each
	// typed condition in its own spanset and intersect them at trace scope so
	// a real multi-span execution remains searchable.
	spanSets := []string{"{ " + businessTracePredicate + " }"}
	for _, filter := range []struct {
		field string
		value string
	}{
		{field: "resource.service.name", value: search.Service},
		{field: "span.domainry.owner", value: search.Owner},
		{field: "span.domainry.module", value: search.Module},
		{field: "span.domainry.span.kind", value: search.SpanKind},
		{field: "span.domainry.execution_id", value: search.ExecutionID},
		{field: "span.domainry.thread_id", value: search.ThreadID},
		{field: "span.gen_ai.request.model", value: search.Model},
		{field: "span.domainry.tool.name", value: search.Tool},
	} {
		value := strings.TrimSpace(filter.value)
		if value == "" {
			continue
		}
		if !stableValue.MatchString(value) {
			return "", fmt.Errorf("trace filter %s is invalid", filter.field)
		}
		spanSets = append(spanSets, "{ "+filter.field+" = "+strconv.Quote(value)+" }")
	}
	switch search.Status {
	case "", monitoring.TraceStatusUnknown:
	case monitoring.TraceStatusOK:
		spanSets = append(spanSets, "{ span:status = ok }")
	case monitoring.TraceStatusError:
		spanSets = append(spanSets, "{ span:status = error }")
	default:
		return "", errors.New("trace status filter is invalid")
	}
	if search.MinimumDuration < 0 || search.MaximumDuration < 0 || (search.MaximumDuration > 0 && search.MinimumDuration > search.MaximumDuration) {
		return "", errors.New("trace duration filter is invalid")
	}
	if search.MinimumDuration > 0 {
		spanSets = append(spanSets, "{ trace:duration >= "+durationLiteral(search.MinimumDuration)+" }")
	}
	if search.MaximumDuration > 0 {
		spanSets = append(spanSets, "{ trace:duration <= "+durationLiteral(search.MaximumDuration)+" }")
	}
	return strings.Join(spanSets, " && ") + " | select(span.domainry.owner, span.domainry.module, span.domainry.execution_id, span.domainry.thread_id) with (most_recent = true)", nil
}

func durationLiteral(value time.Duration) string {
	if value%time.Second == 0 {
		return strconv.FormatInt(int64(value/time.Second), 10) + "s"
	}
	return strconv.FormatInt(value.Milliseconds(), 10) + "ms"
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

func internalHTTPHost(host string) bool {
	host = strings.ToLower(strings.TrimSpace(host))
	return host == "localhost" || host == "127.0.0.1" || host == "::1" || (!strings.Contains(host, ".") && !strings.Contains(host, ":"))
}
