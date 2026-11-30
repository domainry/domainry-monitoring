package prometheus

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

func TestInstantUsesFixedCatalogAndPreservesMissingAsUnknown(t *testing.T) {
	queries := make(chan url.Values, 2)
	call := 0
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		queries <- request.URL.Query()
		call++
		result := []any{}
		if call == 1 {
			result = []any{map[string]any{"metric": map[string]string{"instance": "runtime:8083", "dimension": "process"}, "value": []any{1795946400.25, "0.96"}}}
		}
		_ = json.NewEncoder(response).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": result}})
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 29, 16, 0, 0, 0, time.UTC)
	available, err := client.Instant(t.Context(), monitoring.MetricProcessCapacityUtilization, at)
	if err != nil {
		t.Fatal(err)
	}
	if available.Availability != monitoring.SignalAvailable || len(available.Samples) != 1 || available.Samples[0].Value != 0.96 {
		t.Fatalf("available=%#v", available)
	}
	if query := <-queries; query.Get("query") != queryCatalog[monitoring.MetricProcessCapacityUtilization] || query.Get("time") == "" {
		t.Fatalf("query=%v", query)
	}
	missing, err := client.Instant(t.Context(), monitoring.MetricProcessCapacityUtilization, at)
	if err != nil {
		t.Fatal(err)
	}
	if missing.Availability != monitoring.SignalUnknown || len(missing.Samples) != 0 {
		t.Fatalf("missing=%#v", missing)
	}
	<-queries
}

func TestTargetHealthKeepsOptionalStandaloneTargetsVisible(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if got := request.URL.Query().Get("query"); got != `up{job="domainry-targets"}` {
			t.Fatalf("target health query = %q", got)
		}
		_ = json.NewEncoder(response).Encode(map[string]any{
			"status": "success",
			"data": map[string]any{
				"resultType": "vector",
				"result": []any{
					map[string]any{"metric": map[string]string{"owner": "monitoring"}, "value": []any{1795946400, "1"}},
					map[string]any{"metric": map[string]string{"owner": "agent", "target_required": "optional"}, "value": []any{1795946400, "0"}},
				},
			},
		})
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Instant(t.Context(), monitoring.MetricTargetHealth, time.Unix(1795946400, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	if result.Availability != monitoring.SignalAvailable || len(result.Samples) != 2 {
		t.Fatalf("result=%#v", result)
	}
	var optionalVisible bool
	for _, sample := range result.Samples {
		if sample.Labels["owner"] == "agent" && sample.Labels["target_required"] == "optional" && sample.Value == 0 {
			optionalVisible = true
		}
	}
	if !optionalVisible {
		t.Fatalf("optional down target was hidden: %#v", result.Samples)
	}
}

func TestOwnerControlInfoUsesFixedAggregationAndPreservesPolicyLabels(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if got := request.URL.Query().Get("query"); got != queryCatalog[monitoring.MetricOwnerControlInfo] || !strings.Contains(got, "domainry_owner_control_info == 1") || !strings.Contains(got, "label_replace") {
			t.Fatalf("control query = %q", got)
		}
		_ = json.NewEncoder(response).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "vector", "result": []any{
			map[string]any{"metric": map[string]string{"owner": "agent", "module": "agent", "key": "retry", "label": "Retry Agent task", "effect": "write", "risk": "high", "permission": "agent.operations.retry", "service_name": "domainry-runtime"}, "value": []any{1795946400, "1"}},
		}}})
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	result, err := client.Instant(t.Context(), monitoring.MetricOwnerControlInfo, time.Unix(1795946400, 0).UTC())
	if err != nil || result.Availability != monitoring.SignalAvailable || len(result.Samples) != 1 || result.Samples[0].Labels["permission"] != "agent.operations.retry" || result.Samples[0].Labels["risk"] != "high" {
		t.Fatalf("result=%#v err=%v", result, err)
	}
}

func TestOwnerCapacityAndQueueQueriesRestoreSourceOwnedOwner(t *testing.T) {
	for _, key := range []monitoring.MetricQueryKey{
		monitoring.MetricOwnerCapacityCurrent,
		monitoring.MetricOwnerCapacityEffectiveLimit,
		monitoring.MetricQueueDepth,
		monitoring.MetricQueueState,
	} {
		query := queryCatalog[key]
		if !strings.Contains(query, "label_replace") || !strings.Contains(query, `"exported_owner"`) {
			t.Fatalf("query %s does not restore source-owned owner: %q", key, query)
		}
	}
}

func TestRangeRejectsUnboundedInputAndProjectsMatrix(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		_ = json.NewEncoder(response).Encode(map[string]any{
			"status": "success", "data": map[string]any{"resultType": "matrix", "result": []any{
				map[string]any{"metric": map[string]string{"service_name": "domainry-runtime"}, "values": [][]any{{1795946400, "0.1"}, {1795946460, "0.2"}}},
			}},
		})
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	end := time.Date(2026, 11, 29, 16, 0, 0, 0, time.UTC)
	if _, err := client.Range(t.Context(), monitoring.MetricRequestErrorRatio, end.Add(-25*time.Hour), end, time.Minute); err == nil {
		t.Fatal("unbounded range accepted")
	}
	result, err := client.Range(t.Context(), monitoring.MetricRequestErrorRatio, end.Add(-time.Hour), end, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if result.Availability != monitoring.SignalAvailable || len(result.Series) != 1 || len(result.Series[0].Samples) != 2 || result.Series[0].Samples[1].Value != 0.2 {
		t.Fatalf("result=%#v", result)
	}
}

func TestClientRejectsUnsupportedQueryAndDoesNotLeakBackendBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusServiceUnavailable)
		_, _ = response.Write([]byte("secret-prometheus-body"))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Instant(t.Context(), monitoring.MetricQueryKey("raw_promql"), time.Now()); err == nil {
		t.Fatal("unsupported query accepted")
	}
	_, err = client.Instant(t.Context(), monitoring.MetricTargetHealth, time.Now())
	if err == nil || strings.Contains(err.Error(), "secret-prometheus-body") {
		t.Fatalf("error=%v", err)
	}
}
