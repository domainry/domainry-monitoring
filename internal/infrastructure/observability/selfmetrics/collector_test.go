package selfmetrics

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	monitoringapplication "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

type metricReaderStub struct{ err error }

func (stub metricReaderStub) Instant(context.Context, monitoringapplication.MetricQueryKey, time.Time) (monitoringapplication.InstantMetricResult, error) {
	return monitoringapplication.InstantMetricResult{}, stub.err
}

func (stub metricReaderStub) Range(context.Context, monitoringapplication.MetricQueryKey, time.Time, time.Time, time.Duration) (monitoringapplication.RangeMetricResult, error) {
	return monitoringapplication.RangeMetricResult{}, stub.err
}

func TestCollectorPublishesBoundedHTTPAndBackendMetrics(t *testing.T) {
	collector := New()
	collector.started = time.Unix(100, 0)
	collector.now = func() time.Time { return time.Unix(105, 0) }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/monitoring/v2/traces/{traceID}/link", func(response http.ResponseWriter, _ *http.Request) { response.WriteHeader(http.StatusBadGateway) })
	collector.HTTP(mux).ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/traces/secret-trace-id/link", nil))
	_, _ = collector.MetricReader(metricReaderStub{err: errors.New("private backend failure")}).Instant(t.Context(), monitoringapplication.MetricProcessCapacityCurrent, time.Now())
	_, _ = collector.MetricReader(metricReaderStub{err: errors.New("private backend failure")}).Range(t.Context(), monitoringapplication.MetricOwnerCapacityCurrent, time.Now().Add(-time.Hour), time.Now(), time.Minute)

	var output strings.Builder
	if err := collector.WritePrometheus(t.Context(), &output); err != nil {
		t.Fatal(err)
	}
	text := output.String()
	for _, expected := range []string{
		"domainry_monitoring_process_uptime_seconds 5.000",
		`route="/api/monitoring/v2/traces/{traceID}/link",status_class="5xx"`,
		`backend="prometheus",operation="instant",outcome="error"`,
		`backend="prometheus",operation="range",outcome="error"`,
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("metrics missing %q:\n%s", expected, text)
		}
	}
	for _, secret := range []string{"secret-trace-id", "private backend failure"} {
		if strings.Contains(text, secret) {
			t.Fatalf("metrics leaked %q:\n%s", secret, text)
		}
	}
}
