package tempo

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

const testTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"

func TestSearchCompilesBoundedFiltersAndProjectsStableSummaries(t *testing.T) {
	queries := make(chan url.Values, 1)
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		queries <- request.URL.Query()
		_ = json.NewEncoder(response).Encode(map[string]any{
			"traces": []map[string]any{{
				"traceID": testTraceID, "rootServiceName": "domainry-runtime", "rootTraceName": "POST /agent/runs",
				"startTimeUnixNano": "1795946400000000000", "durationMs": 812.5,
				"spanSets": []map[string]any{{"spans": []map[string]any{{
					"status": "STATUS_CODE_ERROR",
					"attributes": []map[string]any{
						{"key": "domainry.owner", "value": map[string]string{"stringValue": "agent"}},
						{"key": "domainry.module", "value": map[string]string{"stringValue": "agent"}},
						{"key": "domainry.execution_id", "value": map[string]string{"stringValue": "execution-42"}},
						{"key": "domainry.thread_id", "value": map[string]string{"stringValue": "agentthread_0123456789abcdef"}},
						{"key": "gen_ai.prompt", "value": map[string]string{"stringValue": "customer secret"}},
					},
				}}}},
			}},
			"metrics": map[string]any{"inspectedTraces": 120, "inspectedBytes": "4096"},
		})
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	end := time.Date(2026, 11, 29, 15, 0, 0, 0, time.UTC)
	result, err := client.Search(t.Context(), monitoring.TraceSearch{
		Start: end.Add(-time.Hour), End: end, Limit: 50, Service: "domainry-runtime", Owner: "agent", ThreadID: "agentthread_0123456789abcdef", Status: monitoring.TraceStatusError,
		MinimumDuration: 500 * time.Millisecond,
	})
	if err != nil {
		t.Fatal(err)
	}
	query := <-queries
	traceQL := query.Get("q")
	for _, fragment := range []string{businessTracePredicate, `resource.service.name = "domainry-runtime"`, `span.domainry.owner = "agent"`, `span.domainry.thread_id = "agentthread_0123456789abcdef"`, `span:status = error`, `trace:duration >= 500ms`, `select(span.domainry.owner, span.domainry.module, span.domainry.execution_id, span.domainry.thread_id)`, `most_recent = true`} {
		if !strings.Contains(traceQL, fragment) {
			t.Fatalf("TraceQL %q missing %q", traceQL, fragment)
		}
	}
	if query.Get("limit") != "50" || len(result.Traces) != 1 || result.Traces[0].Status != monitoring.TraceStatusError || !result.Traces[0].DurationKnown || result.InspectedBytes != 4096 || result.InspectedTrace != 120 || !result.InspectedKnown {
		t.Fatalf("query=%v result=%#v", query, result)
	}
	trace := result.Traces[0]
	if trace.Owner != "agent" || trace.Module != "agent" || trace.OwnerExecutionID != "execution-42" || trace.ThreadID != "agentthread_0123456789abcdef" || strings.Contains(strings.Join([]string{trace.Owner, trace.Module, trace.OwnerExecutionID, trace.ThreadID}, " "), "secret") {
		t.Fatalf("unsafe or incomplete trace metadata=%#v", trace)
	}
}

func TestSearchUsesBusinessExecutionCatalogWithoutUserFilters(t *testing.T) {
	end := time.Date(2026, 11, 30, 7, 30, 0, 0, time.UTC)
	query, err := compileSearch(monitoring.TraceSearch{Start: end.Add(-15 * time.Minute), End: end, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(query, businessTracePredicate) || strings.Contains(query, "{}") {
		t.Fatalf("default TraceQL did not use the business execution catalog: %q", query)
	}
	for _, probe := range []string{"/metrics", "/live", "/ready"} {
		if !strings.Contains(query, probe) {
			t.Fatalf("default TraceQL does not exclude probe %q: %q", probe, query)
		}
	}
}

func TestSearchIntersectsCatalogAndTypedFiltersAtTraceScope(t *testing.T) {
	end := time.Date(2026, 11, 30, 7, 30, 0, 0, time.UTC)
	query, err := compileSearch(monitoring.TraceSearch{
		Start: end.Add(-15 * time.Minute), End: end, Limit: 20,
		Service: "domainry-runtime", SpanKind: "use_case", Model: "gpt-domainry", Tool: "search",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, spanSet := range []string{
		"{ " + businessTracePredicate + " }",
		`{ resource.service.name = "domainry-runtime" }`,
		`{ span.domainry.span.kind = "use_case" }`,
		`{ span.gen_ai.request.model = "gpt-domainry" }`,
		`{ span.domainry.tool.name = "search" }`,
	} {
		if !strings.Contains(query, spanSet) {
			t.Fatalf("TraceQL %q missing trace-scope spanset %q", query, spanSet)
		}
	}
	if strings.Contains(query, businessTracePredicate+" &&") {
		t.Fatalf("catalog and typed filters were incorrectly constrained to one span: %q", query)
	}
}

func TestSearchPreservesTempoThreeMissingDurationAndInspectedCountAsUnknown(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte(`{"traces":[{"traceID":"4bf92f3577b34da6a3ce929d0e0e4736","rootServiceName":"crm-runtime","rootTraceName":"select","startTimeUnixNano":"1795946400000000000","spanSets":[{"spans":[{"durationNanos":"54667"}]}]}],"metrics":{"inspectedBytes":"82219","completedJobs":1,"totalJobs":3}}`))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	end := time.Date(2026, 11, 29, 15, 0, 0, 0, time.UTC)
	result, err := client.Search(t.Context(), monitoring.TraceSearch{Start: end.Add(-time.Hour), End: end, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Traces) != 1 || result.Traces[0].DurationKnown || result.Traces[0].DurationMillis != 0 || result.InspectedKnown || result.InspectedTrace != 0 || result.InspectedBytes != 82219 {
		t.Fatalf("Tempo 3 unknown evidence was coerced to a measured zero: %#v", result)
	}
}

func TestSearchRejectsArbitraryTraceQLAndUnboundedRanges(t *testing.T) {
	end := time.Now().UTC()
	for _, search := range []monitoring.TraceSearch{
		{Start: end.Add(-25 * time.Hour), End: end, Limit: 10},
		{Start: end.Add(-time.Hour), End: end, Limit: 201},
		{Start: end.Add(-time.Hour), End: end, Limit: 10, Owner: `agent" } | count() > 0`},
	} {
		if _, err := compileSearch(search); err == nil {
			t.Fatalf("invalid search accepted: %#v", search)
		}
	}
}

func TestTraceProjectsTreeWaterfallSafeAttributesAndLinks(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/api/traces/"+testTraceID {
			t.Fatalf("path=%s", request.URL.Path)
		}
		_, _ = response.Write([]byte(traceFixture))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	trace, err := client.Trace(t.Context(), testTraceID, time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if trace.RootSpanID != "0000000000000001" || trace.RootService != "domainry-runtime" || trace.Status != monitoring.TraceStatusError || trace.DurationMillis != 4000 {
		t.Fatalf("trace=%#v", trace)
	}
	if len(trace.CriticalPathSpanIDs) != 2 || trace.CriticalPathSpanIDs[1] != "0000000000000003" {
		t.Fatalf("critical path=%v", trace.CriticalPathSpanIDs)
	}
	if len(trace.LinkedExecutions) != 1 || trace.LinkedExecutions[0].ExecutionID != "execution-2" {
		t.Fatalf("links=%#v", trace.LinkedExecutions)
	}
	model := trace.Spans[2]
	if model.Service != "domainry-agent" || model.Attributes["gen_ai.request.model"] != "gpt-domainry" {
		t.Fatalf("model span=%#v", model)
	}
	for key, expected := range map[string]any{
		"domainry.span.kind":             "model",
		"domainry.execution_id":          "execution-42",
		"domainry.thread_id":             "agentthread_0123456789abcdef",
		"domainry.content.reference":     "model:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"domainry.step":                  int64(0),
		"domainry.attempt":               int64(2),
		"domainry.finish_reason":         "stop",
		"domainry.gen_ai.first_token_ms": 125.5,
		"gen_ai.system":                  "openai",
		"gen_ai.usage.input_tokens":      int64(41),
		"gen_ai.usage.output_tokens":     int64(7),
		"gen_ai.usage.total_tokens":      int64(48),
		"gen_ai.usage.cost_usd":          0.00025,
	} {
		if model.Attributes[key] != expected {
			t.Fatalf("model attribute %s=%#v want=%#v", key, model.Attributes[key], expected)
		}
	}
	if model.DetailSelector == nil || model.DetailSelector.Owner != "agent" || model.DetailSelector.OwnerExecutionID != "execution-42" || model.DetailSelector.ContentReference != "model:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" || model.DetailSelector.Step == nil || *model.DetailSelector.Step != 0 || model.DetailSelector.Attempt == nil || *model.DetailSelector.Attempt != 2 {
		t.Fatalf("model detail selector=%+v", model.DetailSelector)
	}
	if _, leaked := model.Attributes["gen_ai.prompt"]; leaked {
		t.Fatalf("sensitive prompt leaked: %#v", model.Attributes)
	}
}

func TestTraceProjectsTempoThreeOTLPBase64Identifiers(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		_, _ = response.Write([]byte(`{"batches":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"domainry-agent"}}]},"scopeSpans":[{"spans":[{"traceId":"S/kvNXezTaac6SnQ4ORzZg==","spanId":"AAAAAAAAAAE=","name":"agent.run","startTimeUnixNano":"1000000000","endTimeUnixNano":"2000000000","attributes":[{"key":"domainry.owner","value":{"stringValue":"agent"}},{"key":"domainry.execution_id","value":{"stringValue":"run-1"}}],"status":{"code":"STATUS_CODE_OK"}}]}]}]}`))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	trace, err := client.Trace(t.Context(), "4bf92f3577b34da69ce929d0e0e47366", time.Time{}, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if trace.RootSpanID != "0000000000000001" || len(trace.Spans) != 1 || trace.Spans[0].SpanID != "0000000000000001" {
		t.Fatalf("trace=%#v", trace)
	}
}

func TestClientBoundsResponsesAndDoesNotCopyBackendBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/api/search" {
			response.WriteHeader(http.StatusServiceUnavailable)
			_, _ = response.Write([]byte("secret-tempo-body"))
			return
		}
		_, _ = response.Write([]byte(strings.Repeat("x", 65)))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client(), MaxResponseBytes: 64})
	if err != nil {
		t.Fatal(err)
	}
	end := time.Now().UTC()
	_, err = client.Search(t.Context(), monitoring.TraceSearch{Start: end.Add(-time.Hour), End: end, Limit: 10})
	if err == nil || strings.Contains(err.Error(), "secret-tempo-body") {
		t.Fatalf("search error=%v", err)
	}
	_, err = client.Trace(t.Context(), testTraceID, time.Time{}, time.Time{})
	if err == nil || !strings.Contains(err.Error(), "exceeds 64 bytes") {
		t.Fatalf("trace error=%v", err)
	}
}

const traceFixture = `{
  "batches": [
    {
      "resource": {"attributes": [{"key":"service.name","value":{"stringValue":"domainry-runtime"}}]},
      "scopeSpans": [{"spans": [
        {"traceId":"4bf92f3577b34da6a3ce929d0e0e4736","spanId":"0000000000000001","name":"POST /agent/runs","kind":"SPAN_KIND_SERVER","startTimeUnixNano":"1000000000","endTimeUnixNano":"5000000000","attributes":[{"key":"domainry.owner","value":{"stringValue":"runtime"}}],"status":{"code":"STATUS_CODE_OK"}},
        {"traceId":"4bf92f3577b34da6a3ce929d0e0e4736","spanId":"0000000000000002","parentSpanId":"0000000000000001","name":"SQL select","kind":"SPAN_KIND_CLIENT","startTimeUnixNano":"2000000000","endTimeUnixNano":"3000000000","attributes":[{"key":"db.statement","value":{"stringValue":"SELECT secret FROM private"}},{"key":"db.system.name","value":{"stringValue":"sqlite"}}],"status":{"code":2}}
      ]}]
    },
    {
      "resource": {"attributes": [{"key":"service.name","value":{"stringValue":"domainry-agent"}}]},
      "scopeSpans": [{"spans": [
        {"traceId":"4bf92f3577b34da6a3ce929d0e0e4736","spanId":"0000000000000003","parentSpanId":"0000000000000001","name":"model.generate","kind":"SPAN_KIND_CLIENT","startTimeUnixNano":"2500000000","endTimeUnixNano":"4500000000","attributes":[{"key":"domainry.owner","value":{"stringValue":"agent"}},{"key":"domainry.module","value":{"stringValue":"agent"}},{"key":"domainry.operation.key","value":{"stringValue":"agent.conversation.model"}},{"key":"domainry.span.kind","value":{"stringValue":"model"}},{"key":"domainry.execution_id","value":{"stringValue":"execution-42"}},{"key":"domainry.thread_id","value":{"stringValue":"agentthread_0123456789abcdef"}},{"key":"domainry.content.reference","value":{"stringValue":"model:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},{"key":"domainry.step","value":{"intValue":"0"}},{"key":"domainry.attempt","value":{"intValue":"2"}},{"key":"domainry.finish_reason","value":{"stringValue":"stop"}},{"key":"domainry.gen_ai.first_token_ms","value":{"doubleValue":125.5}},{"key":"gen_ai.system","value":{"stringValue":"openai"}},{"key":"gen_ai.request.model","value":{"stringValue":"gpt-domainry"}},{"key":"gen_ai.usage.input_tokens","value":{"intValue":"41"}},{"key":"gen_ai.usage.output_tokens","value":{"intValue":"7"}},{"key":"gen_ai.usage.total_tokens","value":{"intValue":"48"}},{"key":"gen_ai.usage.cost_usd","value":{"doubleValue":0.00025}},{"key":"gen_ai.prompt","value":{"stringValue":"customer secret"}}],"status":{"code":"STATUS_CODE_UNSET"},"links":[{"traceId":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","spanId":"0000000000000009","attributes":[{"key":"domainry.execution_id","value":{"stringValue":"execution-2"}}]}]}
      ]}]
    }
  ]
}`
