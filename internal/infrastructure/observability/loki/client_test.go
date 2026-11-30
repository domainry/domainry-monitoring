package loki

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTraceLogsUsesFixedTraceQueryTenantAndBounds(t *testing.T) {
	type requestEvidence struct{ tenant, query, limit string }
	evidence := make(chan requestEvidence, 1)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		evidence <- requestEvidence{tenant: request.Header.Get("X-Scope-OrgID"), query: request.URL.Query().Get("query"), limit: request.URL.Query().Get("limit")}
		_ = json.NewEncoder(response).Encode(map[string]any{
			"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{
				map[string]any{"stream": map[string]string{"service_name": "domainry-agent", "deployment_environment": "local"}, "values": [][]string{{"1795946400000000000", `{"level":"error","trace_id":"4bf92f3577b34da6a3ce929d0e0e4736","msg":"model failed","access_token":"must-not-escape"}`}}},
			}},
		})
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, Tenant: "runtime|critical", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	end := time.Date(2026, 11, 29, 16, 0, 0, 0, time.UTC)
	logs, err := client.TraceLogs(t.Context(), "4bf92f3577b34da6a3ce929d0e0e4736", end.Add(-time.Minute), end, 100)
	if err != nil {
		t.Fatal(err)
	}
	request := <-evidence
	if request.tenant != "runtime|critical" || request.limit != "100" || !strings.Contains(request.query, `trace_id="4bf92f3577b34da6a3ce929d0e0e4736"`) {
		t.Fatalf("request=%#v", request)
	}
	if len(logs) != 1 || logs[0].Service != "domainry-agent" || !strings.Contains(logs[0].Line, "model failed") || strings.Contains(logs[0].Line, "must-not-escape") {
		t.Fatalf("logs=%#v", logs)
	}
}

func TestTraceLogsRejectsInvalidIdentityAndRange(t *testing.T) {
	client, err := NewClient(Config{Endpoint: "http://loki:3100", Tenant: "runtime"})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := client.TraceLogs(t.Context(), `bad"} |= "secret`, now.Add(-time.Minute), now, 100); err == nil {
		t.Fatal("invalid trace ID accepted")
	}
	if _, err := client.TraceLogs(t.Context(), "4bf92f3577b34da6a3ce929d0e0e4736", now.Add(-2*time.Hour), now, 100); err == nil {
		t.Fatal("unbounded log range accepted")
	}
}

func TestTraceLogsDoesNotLeakBackendBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusServiceUnavailable)
		_, _ = response.Write([]byte("secret-loki-body"))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, Tenant: "runtime", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	_, err = client.TraceLogs(t.Context(), "4bf92f3577b34da6a3ce929d0e0e4736", now.Add(-time.Minute), now, 10)
	if err == nil || strings.Contains(err.Error(), "secret-loki-body") {
		t.Fatalf("error=%v", err)
	}
}

func TestTraceLogsProjectsOnlyStableSafeLabels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(response).Encode(map[string]any{
			"status": "success", "data": map[string]any{"resultType": "streams", "result": []any{
				map[string]any{"stream": map[string]string{
					"service_name": "domainry-monitoring-server", "deployment_environment": "local", "level": "error",
					"trace_id": "4bf92f3577b34da6a3ce929d0e0e4736", "span_id": "00f067aa0ba902b7",
					"workspace_id": "workspace-private", "authorization": "Bearer must-not-escape", "payload": "private",
				}, "values": [][]string{{"1795946400000000000", `{"msg":"failed"}`}}},
			}},
		})
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, Tenant: "runtime", HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	end := time.Date(2026, 11, 29, 16, 0, 0, 0, time.UTC)
	logs, err := client.TraceLogs(t.Context(), "4bf92f3577b34da6a3ce929d0e0e4736", end.Add(-time.Minute), end, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 1 || logs[0].Service != "domainry-monitoring-server" || logs[0].Labels["service_name"] != "domainry-monitoring-server" {
		t.Fatalf("logs=%#v", logs)
	}
	for _, forbidden := range []string{"trace_id", "span_id", "workspace_id", "authorization", "payload"} {
		if _, exists := logs[0].Labels[forbidden]; exists {
			t.Fatalf("unsafe or high-cardinality label %q escaped: %#v", forbidden, logs[0].Labels)
		}
	}
}
