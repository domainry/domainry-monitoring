package selfmetrics

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	monitoringapplication "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

type metricKey struct {
	backend   string
	operation string
	outcome   string
}

type metricValue struct {
	count    uint64
	duration float64
}

type httpKey struct {
	route       string
	statusClass string
}

// Collector owns low-cardinality Monitor process metrics. It contains no
// query text, trace ID, URL, tenant, or user-controlled label.
type Collector struct {
	mu       sync.RWMutex
	started  time.Time
	backends map[metricKey]metricValue
	requests map[httpKey]uint64
	now      func() time.Time
}

func New() *Collector {
	return &Collector{
		started: time.Now().UTC(), backends: map[metricKey]metricValue{}, requests: map[httpKey]uint64{},
		now: time.Now,
	}
}

func (collector *Collector) observeBackend(backend, operation string, started time.Time, err error) {
	if collector == nil {
		return
	}
	outcome := "success"
	if err != nil {
		outcome = "error"
	}
	key := metricKey{backend: boundedBackend(backend), operation: boundedOperation(operation), outcome: outcome}
	collector.mu.Lock()
	value := collector.backends[key]
	value.count++
	value.duration += time.Since(started).Seconds()
	collector.backends[key] = value
	collector.mu.Unlock()
}

func (collector *Collector) HTTP(next http.Handler) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		recorder := &statusRecorder{ResponseWriter: writer, status: http.StatusOK}
		next.ServeHTTP(recorder, request)
		if collector == nil {
			return
		}
		key := httpKey{route: boundedRoute(request.Pattern), statusClass: fmt.Sprintf("%dxx", recorder.status/100)}
		collector.mu.Lock()
		collector.requests[key]++
		collector.mu.Unlock()
	})
}

func (collector *Collector) WritePrometheus(_ context.Context, writer io.Writer) error {
	if collector == nil {
		return nil
	}
	collector.mu.RLock()
	backends := make(map[metricKey]metricValue, len(collector.backends))
	for key, value := range collector.backends {
		backends[key] = value
	}
	requests := make(map[httpKey]uint64, len(collector.requests))
	for key, value := range collector.requests {
		requests[key] = value
	}
	started := collector.started
	now := collector.now
	collector.mu.RUnlock()
	if now == nil {
		now = time.Now
	}
	if _, err := fmt.Fprintf(writer, "# HELP domainry_monitoring_process_uptime_seconds Monitor process uptime.\n# TYPE domainry_monitoring_process_uptime_seconds gauge\ndomainry_monitoring_process_uptime_seconds %.3f\n", max(0, now().UTC().Sub(started).Seconds())); err != nil {
		return err
	}
	if _, err := io.WriteString(writer, "# HELP domainry_monitoring_http_requests_total Monitor HTTP requests by bounded route and status class.\n# TYPE domainry_monitoring_http_requests_total counter\n"); err != nil {
		return err
	}
	httpKeys := make([]httpKey, 0, len(requests))
	for key := range requests {
		httpKeys = append(httpKeys, key)
	}
	sort.Slice(httpKeys, func(i, j int) bool {
		if httpKeys[i].route != httpKeys[j].route {
			return httpKeys[i].route < httpKeys[j].route
		}
		return httpKeys[i].statusClass < httpKeys[j].statusClass
	})
	for _, key := range httpKeys {
		if _, err := fmt.Fprintf(writer, "domainry_monitoring_http_requests_total{route=%q,status_class=%q} %d\n", key.route, key.statusClass, requests[key]); err != nil {
			return err
		}
	}
	if _, err := io.WriteString(writer, "# HELP domainry_monitoring_backend_queries_total Monitor backend queries by bounded backend, operation and outcome.\n# TYPE domainry_monitoring_backend_queries_total counter\n# HELP domainry_monitoring_backend_query_duration_seconds Monitor backend query duration.\n# TYPE domainry_monitoring_backend_query_duration_seconds summary\n"); err != nil {
		return err
	}
	backendKeys := make([]metricKey, 0, len(backends))
	for key := range backends {
		backendKeys = append(backendKeys, key)
	}
	sort.Slice(backendKeys, func(i, j int) bool {
		left, right := backendKeys[i], backendKeys[j]
		if left.backend != right.backend {
			return left.backend < right.backend
		}
		if left.operation != right.operation {
			return left.operation < right.operation
		}
		return left.outcome < right.outcome
	})
	for _, key := range backendKeys {
		value := backends[key]
		labels := fmt.Sprintf("backend=%q,operation=%q,outcome=%q", key.backend, key.operation, key.outcome)
		if _, err := fmt.Fprintf(writer, "domainry_monitoring_backend_queries_total{%s} %d\ndomainry_monitoring_backend_query_duration_seconds_sum{%s} %.9f\ndomainry_monitoring_backend_query_duration_seconds_count{%s} %d\n", labels, value.count, labels, value.duration, labels, value.count); err != nil {
			return err
		}
	}
	return nil
}

func (collector *Collector) MetricReader(next monitoringapplication.MetricReader) monitoringapplication.MetricReader {
	return metricReader{next: next, collector: collector}
}

func (collector *Collector) AlertReader(next monitoringapplication.AlertReader) monitoringapplication.AlertReader {
	return alertReader{next: next, collector: collector}
}

func (collector *Collector) TraceReader(next monitoringapplication.TraceReader) monitoringapplication.TraceReader {
	return traceReader{next: next, collector: collector}
}

func (collector *Collector) LogReader(next monitoringapplication.LogReader) monitoringapplication.LogReader {
	return logReader{next: next, collector: collector}
}

type metricReader struct {
	next      monitoringapplication.MetricReader
	collector *Collector
}

func (reader metricReader) Instant(ctx context.Context, key monitoringapplication.MetricQueryKey, at time.Time) (result monitoringapplication.InstantMetricResult, err error) {
	started := time.Now()
	defer func() { reader.collector.observeBackend("prometheus", "instant", started, err) }()
	return reader.next.Instant(ctx, key, at)
}

func (reader metricReader) Range(ctx context.Context, key monitoringapplication.MetricQueryKey, start, end time.Time, step time.Duration) (result monitoringapplication.RangeMetricResult, err error) {
	started := time.Now()
	defer func() { reader.collector.observeBackend("prometheus", "range", started, err) }()
	return reader.next.Range(ctx, key, start, end, step)
}

type alertReader struct {
	next      monitoringapplication.AlertReader
	collector *Collector
}

func (reader alertReader) Active(ctx context.Context) (result []monitoringapplication.AlertView, err error) {
	started := time.Now()
	defer func() { reader.collector.observeBackend("alertmanager", "active", started, err) }()
	return reader.next.Active(ctx)
}

type traceReader struct {
	next      monitoringapplication.TraceReader
	collector *Collector
}

func (reader traceReader) Search(ctx context.Context, search monitoringapplication.TraceSearch) (result monitoringapplication.TraceSearchResult, err error) {
	started := time.Now()
	defer func() { reader.collector.observeBackend("tempo", "search", started, err) }()
	return reader.next.Search(ctx, search)
}

func (reader traceReader) Trace(ctx context.Context, traceID string, start, end time.Time) (result monitoringapplication.ExecutionTrace, err error) {
	started := time.Now()
	defer func() { reader.collector.observeBackend("tempo", "trace", started, err) }()
	return reader.next.Trace(ctx, traceID, start, end)
}

type logReader struct {
	next      monitoringapplication.LogReader
	collector *Collector
}

func (reader logReader) TraceLogs(ctx context.Context, traceID string, start, end time.Time, limit int) (result []monitoringapplication.TraceLog, err error) {
	started := time.Now()
	defer func() { reader.collector.observeBackend("loki", "trace_logs", started, err) }()
	return reader.next.TraceLogs(ctx, traceID, start, end, limit)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (recorder *statusRecorder) WriteHeader(status int) {
	recorder.status = status
	recorder.ResponseWriter.WriteHeader(status)
}

func (recorder *statusRecorder) Unwrap() http.ResponseWriter { return recorder.ResponseWriter }

func boundedRoute(pattern string) string {
	pattern = strings.TrimSpace(pattern)
	if pattern == "GET /" || pattern == "" {
		return "/web"
	}
	if _, route, found := strings.Cut(pattern, " "); found {
		pattern = route
	}
	switch pattern {
	case "/live", "/ready", "/api/monitoring/v2/overview", "/api/monitoring/v2/services", "/api/monitoring/v2/modules",
		"/api/monitoring/v2/capacities", "/api/monitoring/v2/capacity-report", "/api/monitoring/v2/queues", "/api/monitoring/v2/diagnoses", "/api/monitoring/v2/alerts",
		"/api/monitoring/v2/traces", "/api/monitoring/v2/traces/{traceID}/link", "/api/monitoring/v2/logs", "/api/monitoring/v2/pipeline":
		return pattern
	default:
		return "/other"
	}
}

func boundedBackend(value string) string {
	switch strings.TrimSpace(value) {
	case "prometheus", "alertmanager", "tempo", "loki":
		return strings.TrimSpace(value)
	default:
		return "other"
	}
}

func boundedOperation(value string) string {
	switch strings.TrimSpace(value) {
	case "instant", "range", "active", "search", "trace", "trace_logs":
		return strings.TrimSpace(value)
	default:
		return "other"
	}
}
