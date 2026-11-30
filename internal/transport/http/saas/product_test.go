package saas

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	identitysdk "github.com/domainry/domainry-identity-sdk"
	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

type productMetricReader struct{ at time.Time }

func (reader productMetricReader) Instant(_ context.Context, key monitoring.MetricQueryKey, _ time.Time) (monitoring.InstantMetricResult, error) {
	labels := map[string]string{"service_name": "domainry-runtime", "instance": "runtime:8083"}
	switch key {
	case monitoring.MetricProcessCapacityCurrent:
		return monitoring.InstantMetricResult{Availability: monitoring.SignalAvailable, Samples: []monitoring.MetricSample{{Labels: labels, ObservedAt: reader.at, Value: 4}}}, nil
	case monitoring.MetricProcessCapacityLimit:
		return monitoring.InstantMetricResult{Availability: monitoring.SignalAvailable, Samples: []monitoring.MetricSample{{Labels: labels, ObservedAt: reader.at, Value: 10}}}, nil
	case monitoring.MetricDatabasePoolCurrent:
		return monitoring.InstantMetricResult{Availability: monitoring.SignalAvailable, Samples: []monitoring.MetricSample{{Labels: labels, ObservedAt: reader.at, Value: 2}}}, nil
	case monitoring.MetricDatabasePoolLimit:
		return monitoring.InstantMetricResult{Availability: monitoring.SignalAvailable, Samples: []monitoring.MetricSample{{Labels: labels, ObservedAt: reader.at, Value: 8}}}, nil
	case monitoring.MetricMonitoringBackendHealth:
		jobs := []string{"prometheus", "alertmanager", "tempo", "loki", "otel-collector", "alloy"}
		result := monitoring.InstantMetricResult{Availability: monitoring.SignalAvailable}
		for _, job := range jobs {
			result.Samples = append(result.Samples, monitoring.MetricSample{Labels: map[string]string{"job": job}, ObservedAt: reader.at, Value: 1})
		}
		return result, nil
	case monitoring.MetricTargetHealth:
		return monitoring.InstantMetricResult{Availability: monitoring.SignalAvailable, Samples: []monitoring.MetricSample{{Labels: map[string]string{"job": "domainry-targets"}, ObservedAt: reader.at, Value: 1}}}, nil
	case monitoring.MetricOwnerControlInfo:
		return monitoring.InstantMetricResult{Availability: monitoring.SignalAvailable, Samples: []monitoring.MetricSample{{Labels: map[string]string{"owner": "agent", "module": "agent", "service_name": "domainry-runtime", "key": "retry", "label": "Retry Agent task", "effect": "write", "risk": "high", "permission": "agent.operations.retry"}, ObservedAt: reader.at, Value: 1}}}, nil
	default:
		return monitoring.InstantMetricResult{}, nil
	}
}

func (reader productMetricReader) Range(_ context.Context, key monitoring.MetricQueryKey, start, _ time.Time, _ time.Duration) (monitoring.RangeMetricResult, error) {
	if key != monitoring.MetricOwnerCapacityCurrent && key != monitoring.MetricOwnerCapacityEffectiveLimit && key != monitoring.MetricOwnerCapacityLimit {
		return monitoring.RangeMetricResult{}, nil
	}
	labels := map[string]string{"owner": "runtime", "service_name": "domainry-runtime", "instance": "runtime:8083", "key": "http_process", "unit": "requests"}
	value := 4.0
	if key != monitoring.MetricOwnerCapacityCurrent {
		value = 10
	}
	return monitoring.RangeMetricResult{Availability: monitoring.SignalAvailable, Series: []monitoring.MetricSeries{{Labels: labels, Samples: []monitoring.MetricPoint{{ObservedAt: start, Value: value}, {ObservedAt: start.Add(5 * time.Minute), Value: value}}}}}, nil
}

type productAlertReader struct{}

func (productAlertReader) Active(context.Context) ([]monitoring.AlertView, error) {
	return []monitoring.AlertView{}, nil
}

type productControlTarget struct {
	calls int
	now   time.Time
}

func (target *productControlTarget) Execute(_ context.Context, request monitoringcontract.ControlRequest, credential monitoring.ControlCredential, key string) (monitoringcontract.ControlReceipt, error) {
	target.calls++
	if credential.Authorization != "Bearer user-session" || credential.WorkspaceID != "workspace-1" || key != "control-1" {
		return monitoringcontract.ControlReceipt{}, errors.New("unexpected forwarded control identity")
	}
	return monitoringcontract.ControlReceipt{
		ContractVersion: monitoringcontract.ControlContractVersion, Owner: request.Owner, Control: request.Control, ResourceType: request.ResourceType, ResourceID: request.ResourceID,
		OperationID: "operation-1", Outcome: "succeeded", ResourceState: "succeeded", ExecutedAt: target.now,
		Verification: &monitoringcontract.ControlVerification{Status: monitoringcontract.ControlVerificationVerified, ResourceState: "succeeded", QueueKey: "report.snapshot_recovery", QueueState: monitoringcontract.ControlQueueConverged, ObservedAt: target.now},
	}, nil
}

type productControlAlertReader struct {
	calls int
	now   time.Time
}

func (reader *productControlAlertReader) Active(context.Context) ([]monitoring.AlertView, error) {
	reader.calls++
	if reader.calls == 1 {
		return []monitoring.AlertView{{Fingerprint: "0123456789abcdef", Name: "DomainryReportSnapshotFailed", Owner: "report", State: monitoring.AlertStateFiring, StartedAt: reader.now.Add(-time.Minute)}}, nil
	}
	return []monitoring.AlertView{}, nil
}

type productTraceReader struct{ at time.Time }

func (reader productTraceReader) Search(_ context.Context, search monitoring.TraceSearch) (monitoring.TraceSearchResult, error) {
	return monitoring.TraceSearchResult{Traces: []monitoring.TraceSummary{{
		TraceID: "0123456789abcdef0123456789abcdef", RootService: "domainry-runtime", RootName: "GET /api/orders", StartedAt: reader.at, DurationMillis: 25, Status: search.Status,
	}}}, nil
}

func (reader productTraceReader) Trace(_ context.Context, traceID string, _, _ time.Time) (monitoring.ExecutionTrace, error) {
	return monitoring.ExecutionTrace{TraceID: traceID, StartedAt: reader.at, EndedAt: reader.at.Add(time.Second), DurationMillis: 1000, Status: monitoring.TraceStatusOK, Spans: []monitoring.ExecutionSpan{{SpanID: "0123456789abcdef", Service: "domainry-runtime", StartedAt: reader.at, DurationMillis: 1000, Attributes: map[string]any{"domainry.owner": "runtime", "domainry.execution_id": "execution-1"}}}}, nil
}

type productLogReader struct{}

func (productLogReader) TraceLogs(_ context.Context, _ string, start, _ time.Time, _ int) ([]monitoring.TraceLog, error) {
	return []monitoring.TraceLog{{Timestamp: start, Service: "domainry-runtime", Line: "request failed"}}, nil
}

type productLinkBuilder struct{}

func (productLinkBuilder) Trace(traceID string, start, end time.Time) (monitoring.TraceLink, error) {
	return monitoring.TraceLink{TraceID: traceID, StartedAt: start, EndedAt: end, GrafanaURL: "http://127.0.0.1:3000/explore?fixed=1"}, nil
}

type productDiagnosisProvider struct{ calls int }

func (provider *productDiagnosisProvider) Model() string { return "model-safe" }

func (provider *productDiagnosisProvider) Summarize(context.Context, monitoring.DiagnosisSummaryEvidence) (monitoring.DiagnosisInference, error) {
	provider.calls++
	return monitoring.DiagnosisInference{Summary: "容量证据需要关注。", SuggestedChecks: []string{"检查当前余量"}, Uncertainties: []string{"缺少长期趋势"}}, nil
}

func productQueries(t *testing.T) *monitoring.QueryService {
	t.Helper()
	at := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	service, err := monitoring.NewQueryService(monitoring.QueryDependencies{
		Metrics: productMetricReader{at: at}, Alerts: productAlertReader{}, Traces: productTraceReader{at: at}, Logs: productLogReader{}, Links: productLinkBuilder{}, Now: func() time.Time { return at },
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestProductReadAPIRequiresAuthUnlessLocalReadOnlyIsExplicit(t *testing.T) {
	protected, err := New(Options{Queries: productQueries(t), ProductGuard: testProductGuard(map[string]bool{
		monitoring.PermissionOverviewRead: true,
	})})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	protected.Routes().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/overview", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("protected status=%d body=%s", response.Code, response.Body.String())
	}
	forbidden := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/capacities", nil)
	request.Header.Set("Authorization", "Bearer user-session")
	protected.Routes().ServeHTTP(forbidden, request)
	if forbidden.Code != http.StatusForbidden {
		t.Fatalf("cross-permission status=%d body=%s", forbidden.Code, forbidden.Body.String())
	}
	authorized := httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/overview", nil)
	request.Header.Set("Authorization", "Bearer user-session")
	protected.Routes().ServeHTTP(authorized, request)
	if authorized.Code != http.StatusOK {
		t.Fatalf("authorized status=%d body=%s", authorized.Code, authorized.Body.String())
	}

	local, err := New(Options{Queries: productQueries(t), AllowUnauthenticatedRead: true})
	if err != nil {
		t.Fatal(err)
	}
	response = httptest.NewRecorder()
	local.Routes().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/overview", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"capacities"`) || !strings.Contains(response.Body.String(), `"pipeline"`) {
		t.Fatalf("local status=%d body=%s", response.Code, response.Body.String())
	}
	controls := httptest.NewRecorder()
	local.Routes().ServeHTTP(controls, httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/controls", nil))
	if controls.Code != http.StatusOK || !strings.Contains(controls.Body.String(), `"permission":"agent.operations.retry"`) || !strings.Contains(controls.Body.String(), `"availability":"available"`) || !strings.Contains(controls.Body.String(), `"execution_enabled":false`) {
		t.Fatalf("controls status=%d body=%s", controls.Code, controls.Body.String())
	}
	report := httptest.NewRecorder()
	local.Routes().ServeHTTP(report, httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/capacity-report", nil))
	if report.Code != http.StatusOK || !strings.Contains(report.Body.String(), `"key":"http_process"`) || !strings.Contains(report.Body.String(), `"current":4`) || !strings.Contains(report.Body.String(), `"points"`) {
		t.Fatalf("capacity report status=%d body=%s", report.Code, report.Body.String())
	}
}

func TestAIDiagnosisUsesOverviewPermissionAndCannotRunConfiguredWithoutIdentity(t *testing.T) {
	provider := &productDiagnosisProvider{}
	summaries, err := monitoring.NewDiagnosisSummaryService(productQueries(t), provider, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(Options{Queries: productQueries(t), DiagnosisSummaries: summaries, AllowUnauthenticatedRead: true}); err == nil {
		t.Fatal("configured AI diagnosis accepted unauthenticated local mode")
	}
	handler, err := New(Options{Queries: productQueries(t), DiagnosisSummaries: summaries, ProductGuard: testProductGuard(map[string]bool{monitoring.PermissionOverviewRead: true})})
	if err != nil {
		t.Fatal(err)
	}
	unauthorized := httptest.NewRecorder()
	handler.Routes().ServeHTTP(unauthorized, httptest.NewRequest(http.MethodPost, "/api/monitoring/v2/diagnosis-summary", nil))
	if unauthorized.Code != http.StatusUnauthorized || provider.calls != 0 {
		t.Fatalf("status=%d calls=%d", unauthorized.Code, provider.calls)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/monitoring/v2/diagnosis-summary", nil)
	request.Header.Set("Authorization", "Bearer user-session")
	response := httptest.NewRecorder()
	handler.Routes().ServeHTTP(response, request)
	if response.Code != http.StatusOK || provider.calls != 1 || !strings.Contains(response.Body.String(), `"classification":"inference"`) || !strings.Contains(response.Body.String(), `"availability":"available"`) || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d calls=%d headers=%v body=%s", response.Code, provider.calls, response.Header(), response.Body.String())
	}
	denied, err := New(Options{Queries: productQueries(t), DiagnosisSummaries: summaries, ProductGuard: testProductGuard(map[string]bool{})})
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPost, "/api/monitoring/v2/diagnosis-summary", nil)
	request.Header.Set("Authorization", "Bearer user-session")
	response = httptest.NewRecorder()
	denied.Routes().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || provider.calls != 1 {
		t.Fatalf("denied status=%d calls=%d", response.Code, provider.calls)
	}

	notConfigured, err := monitoring.NewDiagnosisSummaryService(productQueries(t), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	local, err := New(Options{Queries: productQueries(t), DiagnosisSummaries: notConfigured, AllowUnauthenticatedRead: true})
	if err != nil {
		t.Fatal(err)
	}
	response = httptest.NewRecorder()
	local.Routes().ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/api/monitoring/v2/diagnosis-summary", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"availability":"not_configured"`) {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestProductControlRequiresIdentityAndReturnsCombinedRecoveryEvidence(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	target := &productControlTarget{now: now}
	alerts := &productControlAlertReader{now: now}
	controls, err := monitoring.NewControlService(target, alerts, []byte(strings.Repeat("k", 32)), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	guard := testProductGuard(map[string]bool{monitoring.PermissionControlExecute: true})
	handler, err := New(Options{Queries: productQueries(t), Controls: controls, ProductGuard: guard})
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"resource_type":"report","resource_id":"sales","reason":"Recover snapshot","alert_fingerprint":"0123456789abcdef"}`)
	request := httptest.NewRequest(http.MethodPost, "/api/monitoring/v2/controls/report/report.retry", bytes.NewReader(payload))
	request.Header.Set("Authorization", "Bearer user-session")
	request.Header.Set("X-Workspace-ID", "workspace-1")
	request.Header.Set("Idempotency-Key", "control-1")
	response := httptest.NewRecorder()
	handler.Routes().ServeHTTP(response, request)
	if response.Code != http.StatusOK || target.calls != 1 || !strings.Contains(response.Body.String(), `"status":"verified"`) || !strings.Contains(response.Body.String(), `"state":"resolved"`) || !strings.Contains(response.Body.String(), `"verification_proof":"`) {
		t.Fatalf("status=%d calls=%d body=%s", response.Code, target.calls, response.Body.String())
	}
	if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("headers=%v", response.Header())
	}

	denied, err := New(Options{Queries: productQueries(t), Controls: controls, ProductGuard: testProductGuard(map[string]bool{})})
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPost, "/api/monitoring/v2/controls/report/report.retry", bytes.NewReader(payload))
	request.Header.Set("Authorization", "Bearer user-session")
	request.Header.Set("X-Workspace-ID", "workspace-1")
	request.Header.Set("Idempotency-Key", "control-2")
	response = httptest.NewRecorder()
	denied.Routes().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden || target.calls != 1 {
		t.Fatalf("denied status=%d calls=%d", response.Code, target.calls)
	}
}

func TestProductControlCannotBeEnabledInUnauthenticatedLocalMode(t *testing.T) {
	now := time.Now().UTC()
	controls, err := monitoring.NewControlService(&productControlTarget{now: now}, &productControlAlertReader{now: now}, []byte(strings.Repeat("k", 32)), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = New(Options{Queries: productQueries(t), Controls: controls, AllowUnauthenticatedRead: true}); err == nil {
		t.Fatal("unauthenticated local mode accepted recovery controls")
	}
}

func testProductGuard(permissions map[string]bool) ProductGuard {
	return func(permission string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			if request.Header.Get("Authorization") != "Bearer user-session" {
				http.Error(response, "unauthorized", http.StatusUnauthorized)
				return
			}
			if !permissions[permission] {
				http.Error(response, "forbidden", http.StatusForbidden)
				return
			}
			identity := identitysdk.RequestIdentity{Principal: identitysdk.Principal{Known: true, WorkspaceID: "workspace-1", UserID: "user-1"}, AccessToken: "user-session"}
			next.ServeHTTP(response, request.WithContext(identitysdk.WithRequestIdentity(request.Context(), identity)))
		})
	}
}

func TestProductTraceAPIRejectsArbitraryQueryAndReturnsFixedLink(t *testing.T) {
	handler, err := New(Options{Queries: productQueries(t), AllowUnauthenticatedRead: true})
	if err != nil {
		t.Fatal(err)
	}
	invalid := httptest.NewRecorder()
	handler.Routes().ServeHTTP(invalid, httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/traces?start=bad&end=bad&limit=10&traceql=%7B%7D", nil))
	if invalid.Code != http.StatusBadRequest || strings.Contains(invalid.Body.String(), "traceql") {
		t.Fatalf("invalid status=%d body=%s", invalid.Code, invalid.Body.String())
	}

	valid := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/traces?start=2026-11-29T11%3A00%3A00Z&end=2026-11-29T12%3A00%3A00Z&limit=10&status=error&owner=runtime", nil)
	handler.Routes().ServeHTTP(valid, request)
	if valid.Code != http.StatusOK || !strings.Contains(valid.Body.String(), `"grafana_url":"http://127.0.0.1:3000/explore?fixed=1"`) {
		t.Fatalf("valid status=%d body=%s", valid.Code, valid.Body.String())
	}

	link := httptest.NewRecorder()
	handler.Routes().ServeHTTP(link, httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/traces/0123456789abcdef0123456789abcdef/link", nil))
	if link.Code != http.StatusOK || !strings.Contains(link.Body.String(), `"grafana_url"`) {
		t.Fatalf("link status=%d body=%s", link.Code, link.Body.String())
	}
}

func TestTraceSearchAcceptsOnlyTypedOwnerDetailFilters(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/traces?start=2026-11-29T11%3A00%3A00Z&end=2026-11-29T12%3A00%3A00Z&limit=10&owner=agent&module=agent&span_kind=model&execution_id=execution-42&model=gpt-domainry&tool=search", nil)
	search, err := traceSearchFromRequest(request)
	if err != nil {
		t.Fatal(err)
	}
	if search.Owner != "agent" || search.Module != "agent" || search.SpanKind != "model" || search.ExecutionID != "execution-42" || search.Model != "gpt-domainry" || search.Tool != "search" {
		t.Fatalf("search=%#v", search)
	}
	request = httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/traces?start=2026-11-29T11%3A00%3A00Z&end=2026-11-29T12%3A00%3A00Z&limit=10&owner=agent%22%20%7D%20%7C%20count%28%29", nil)
	if _, err = traceSearchFromRequest(request); err == nil {
		t.Fatal("expected unsafe owner filter to be rejected by the Tempo query compiler")
	}
}

func TestProductRoutesDeclareExactPermissions(t *testing.T) {
	guard := func(permission string, next http.Handler) http.Handler {
		return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			response.Header().Set("X-Test-Permission", permission)
			next.ServeHTTP(response, request)
		})
	}
	handler, err := New(Options{Queries: productQueries(t), ProductGuard: guard})
	if err != nil {
		t.Fatal(err)
	}
	window := "start=2026-11-29T11%3A00%3A00Z&end=2026-11-29T12%3A00%3A00Z&limit=10"
	tests := []struct{ path, permission string }{
		{path: "/api/monitoring/v2/overview", permission: monitoring.PermissionOverviewRead},
		{path: "/api/monitoring/v2/services", permission: monitoring.PermissionOverviewRead},
		{path: "/api/monitoring/v2/modules", permission: monitoring.PermissionOverviewRead},
		{path: "/api/monitoring/v2/controls", permission: monitoring.PermissionOverviewRead},
		{path: "/api/monitoring/v2/capacities", permission: monitoring.PermissionCapacityRead},
		{path: "/api/monitoring/v2/capacity-report", permission: monitoring.PermissionCapacityRead},
		{path: "/api/monitoring/v2/queues", permission: monitoring.PermissionCapacityRead},
		{path: "/api/monitoring/v2/diagnoses", permission: monitoring.PermissionOverviewRead},
		{path: "/api/monitoring/v2/alerts", permission: monitoring.PermissionAlertRead},
		{path: "/api/monitoring/v2/traces?" + window, permission: monitoring.PermissionTraceRead},
		{path: "/api/monitoring/v2/traces/compare?left=0123456789abcdef0123456789abcdef&right=abcdef0123456789abcdef0123456789", permission: monitoring.PermissionTraceRead},
		{path: "/api/monitoring/v2/executions?" + window + "&owner=runtime&execution_id=execution-1", permission: monitoring.PermissionTraceRead},
		{path: "/api/monitoring/v2/trace-curation", permission: monitoring.PermissionTraceRead},
		{path: "/api/monitoring/v2/traces/0123456789abcdef0123456789abcdef/link", permission: monitoring.PermissionTraceRead},
		{path: "/api/monitoring/v2/logs?trace_id=0123456789abcdef0123456789abcdef&" + window, permission: monitoring.PermissionLogRead},
		{path: "/api/monitoring/v2/pipeline", permission: monitoring.PermissionPipelineRead},
	}
	for _, test := range tests {
		response := httptest.NewRecorder()
		handler.Routes().ServeHTTP(response, httptest.NewRequest(http.MethodGet, test.path, nil))
		if response.Header().Get("X-Test-Permission") != test.permission {
			t.Errorf("route %s permission=%q want=%q", test.path, response.Header().Get("X-Test-Permission"), test.permission)
		}
	}
}

func TestWebHandlerServesSPAWithSecurityHeaders(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "index.html"), []byte("<main>Domainry Monitor</main>"), 0o600); err != nil {
		t.Fatal(err)
	}
	handler, err := New(Options{WebRoot: root})
	if err != nil {
		t.Fatal(err)
	}
	response := httptest.NewRecorder()
	handler.Routes().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/monitor/capacity", nil))
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "Domainry Monitor") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if !strings.Contains(response.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") || response.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("headers=%v", response.Header())
	}
}
