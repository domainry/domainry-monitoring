package monitoring

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type metricReaderStub struct {
	results map[MetricQueryKey]InstantMetricResult
	ranges  map[MetricQueryKey]RangeMetricResult
	errors  map[MetricQueryKey]error
}

func (stub metricReaderStub) Instant(_ context.Context, key MetricQueryKey, _ time.Time) (InstantMetricResult, error) {
	return stub.results[key], stub.errors[key]
}

func (stub metricReaderStub) Range(_ context.Context, key MetricQueryKey, _, _ time.Time, _ time.Duration) (RangeMetricResult, error) {
	return stub.ranges[key], stub.errors[key]
}

type alertReaderStub struct {
	alerts []AlertView
	err    error
}

func (stub alertReaderStub) Active(context.Context) ([]AlertView, error) {
	return stub.alerts, stub.err
}

type traceReaderStub struct {
	result TraceSearchResult
	traces map[string]ExecutionTrace
	err    error
}

type logReaderStub struct {
	logs []TraceLog
	err  error
}

func (stub logReaderStub) TraceLogs(context.Context, string, time.Time, time.Time, int) ([]TraceLog, error) {
	return stub.logs, stub.err
}

func (stub traceReaderStub) Search(context.Context, TraceSearch) (TraceSearchResult, error) {
	return stub.result, stub.err
}

func (stub traceReaderStub) Trace(_ context.Context, traceID string, _, _ time.Time) (ExecutionTrace, error) {
	if stub.err != nil {
		return ExecutionTrace{}, stub.err
	}
	if trace, found := stub.traces[traceID]; found {
		return trace, nil
	}
	return ExecutionTrace{}, errors.New("trace not found")
}

type linkBuilderStub struct{}

func (linkBuilderStub) Trace(traceID string, start, end time.Time) (TraceLink, error) {
	return TraceLink{TraceID: traceID, StartedAt: start, EndedAt: end, GrafanaURL: "http://grafana/explore?fixed=1"}, nil
}

func TestQueryServiceBuildsCapacityAndTraceLinks(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	labels := map[string]string{"owner": "runtime", "module": "runtime", "service_name": "domainry-runtime", "instance": "runtime:8083"}
	queueLabels := map[string]string{"owner": "scheduler", "module": "scheduler", "service_name": "domainry-runtime", "instance": "runtime:8083", "queue": "scheduler.pending"}
	queueStateLabels := map[string]string{"owner": "scheduler", "module": "scheduler", "service_name": "domainry-runtime", "instance": "runtime:8083", "queue": "scheduler.pending", "state": "converging"}
	metrics := metricReaderStub{results: map[MetricQueryKey]InstantMetricResult{
		MetricProcessCapacityCurrent: {Samples: []MetricSample{{Labels: labels, ObservedAt: now, Value: 80}}},
		MetricProcessCapacityLimit:   {Samples: []MetricSample{{Labels: labels, ObservedAt: now, Value: 100}}},
		MetricDatabasePoolCurrent:    {Samples: []MetricSample{{Labels: labels, ObservedAt: now, Value: 5}}},
		MetricDatabasePoolLimit:      {Samples: []MetricSample{{Labels: labels, ObservedAt: now, Value: 20}}},
		MetricQueueDepth:             {Samples: []MetricSample{{Labels: queueLabels, ObservedAt: now, Value: 12}}},
		MetricQueueOldestAge:         {Samples: []MetricSample{{Labels: queueLabels, ObservedAt: now, Value: 35}}},
		MetricQueueArrivalRate:       {Samples: []MetricSample{{Labels: queueLabels, ObservedAt: now, Value: 2}}},
		MetricQueueCompletionRate:    {Samples: []MetricSample{{Labels: queueLabels, ObservedAt: now, Value: 5}}},
		MetricQueueDrainETA:          {Samples: []MetricSample{{Labels: queueLabels, ObservedAt: now, Value: 4}}},
		MetricQueueState:             {Samples: []MetricSample{{Labels: queueStateLabels, ObservedAt: now, Value: 1}}},
	}}
	service, err := NewQueryService(QueryDependencies{Metrics: metrics, Alerts: alertReaderStub{}, Traces: traceReaderStub{result: TraceSearchResult{Traces: []TraceSummary{{TraceID: "0123456789abcdef0123456789abcdef", StartedAt: now, DurationMillis: 12}}}}, Logs: logReaderStub{logs: []TraceLog{{Timestamp: now, Service: "domainry-runtime", Line: "failed"}}}, Links: linkBuilderStub{}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	capacity := service.Capacity(context.Background())
	if len(capacity.Diagnoses) != 2 || capacity.Diagnoses[0].Evidence.Current == nil || capacity.Diagnoses[0].Evidence.Limit == nil {
		t.Fatalf("capacity=%#v", capacity)
	}
	traces, err := service.SearchTraces(context.Background(), TraceSearch{Start: now.Add(-time.Hour), End: now, Limit: 10})
	if err != nil || len(traces.Traces) != 1 || traces.Traces[0].GrafanaURL == "" {
		t.Fatalf("traces=%#v err=%v", traces, err)
	}
	queues := service.Queues(context.Background())
	if len(queues.Queues) != 1 || queues.Queues[0].Depth == nil || *queues.Queues[0].Depth != 12 || queues.Queues[0].OldestAgeSeconds == nil || *queues.Queues[0].OldestAgeSeconds != 35 || queues.Queues[0].ArrivalRate == nil || *queues.Queues[0].ArrivalRate != 2 || queues.Queues[0].CompletionRate == nil || *queues.Queues[0].CompletionRate != 5 || queues.Queues[0].DrainETASeconds == nil || *queues.Queues[0].DrainETASeconds != 4 || queues.Queues[0].State != QueueStateConverging {
		t.Fatalf("queues=%#v", queues)
	}
	services := service.Services(context.Background())
	modules := service.Modules(context.Background())
	if len(services.Items) != 2 || len(modules.Items) != 2 {
		t.Fatalf("services=%#v modules=%#v", services, modules)
	}
	logs, err := service.TraceLogs(context.Background(), "0123456789abcdef0123456789abcdef", now.Add(-time.Minute), now, 10)
	if err != nil || len(logs) != 1 {
		t.Fatalf("logs=%#v err=%v", logs, err)
	}
}

func TestTraceComparisonAndExecutionTimelineKeepIncompleteModelFactsUnknown(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	leftID := "0123456789abcdef0123456789abcdef"
	rightID := "abcdef0123456789abcdef0123456789"
	model := func(id string, input, output any, cost any) ExecutionTrace {
		return ExecutionTrace{TraceID: id, StartedAt: now, EndedAt: now.Add(time.Second), DurationMillis: 1000, Status: TraceStatusOK, Spans: []ExecutionSpan{
			{SpanID: "0000000000000001", Service: "domainry-agent", Owner: "agent", StartedAt: now, DurationMillis: 1000, Attributes: map[string]any{"domainry.owner": "agent", "domainry.execution_id": "execution-42", "domainry.thread_id": "agentthread_0123456789abcdef", "domainry.operation.key": "agent.run"}},
			{SpanID: "0000000000000002", Service: "domainry-agent", Owner: "agent", StartedAt: now.Add(time.Millisecond), DurationMillis: 500, Attributes: map[string]any{"domainry.span.kind": "model", "gen_ai.request.model": "gpt-test", "gen_ai.usage.input_tokens": input, "gen_ai.usage.output_tokens": output, "gen_ai.usage.total_tokens": int64(48), "gen_ai.usage.cost_usd": cost, "domainry.gen_ai.first_token_ms": 120.0}},
			{SpanID: "0000000000000003", Service: "domainry-agent", Owner: "agent", StartedAt: now.Add(2 * time.Millisecond), DurationMillis: 100, Attributes: map[string]any{"domainry.span.kind": "tool", "domainry.tool.name": "search"}},
		}}
	}
	reader := traceReaderStub{
		result: TraceSearchResult{Traces: []TraceSummary{{TraceID: leftID, StartedAt: now, DurationMillis: 1000, DurationKnown: true}, {TraceID: rightID, StartedAt: now, DurationMillis: 1000, DurationKnown: true}}},
		traces: map[string]ExecutionTrace{leftID: model(leftID, int64(41), int64(7), .002), rightID: model(rightID, int64(40), nil, .001)},
	}
	service, err := NewQueryService(QueryDependencies{Metrics: metricReaderStub{}, Alerts: alertReaderStub{}, Traces: reader, Logs: logReaderStub{}, Links: linkBuilderStub{}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	comparison, err := service.CompareTraces(t.Context(), leftID, rightID)
	if err != nil {
		t.Fatal(err)
	}
	if comparison.Left.TotalTokens == nil || *comparison.Left.TotalTokens != 48 || comparison.Right.OutputTokens != nil || comparison.Delta.OutputTokens != nil || comparison.Right.ToolCallCount != 1 || len(comparison.Right.ToolSequence) != 1 {
		t.Fatalf("comparison=%#v", comparison)
	}
	timeline, err := service.ExecutionTimeline(t.Context(), TraceSearch{Start: now.Add(-time.Hour), End: now, Limit: 20, ThreadID: "agentthread_0123456789abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	if timeline.TraceCount != 2 || timeline.ErrorCount != 0 || timeline.TotalTokens == nil || *timeline.TotalTokens != 96 || timeline.OutputTokens != nil || timeline.Availability != SignalAvailable {
		t.Fatalf("timeline=%#v", timeline)
	}
}

func TestQueryServicePreservesUnknownWhenMetricsFail(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	metrics := metricReaderStub{results: map[MetricQueryKey]InstantMetricResult{}, errors: map[MetricQueryKey]error{
		MetricProcessCapacityCurrent: errors.New("backend response must not leak"),
		MetricDatabasePoolCurrent:    errors.New("backend response must not leak"),
	}}
	service, err := NewQueryService(QueryDependencies{Metrics: metrics, Alerts: alertReaderStub{}, Traces: traceReaderStub{}, Logs: logReaderStub{}, Links: linkBuilderStub{}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	capacity := service.Capacity(context.Background())
	if len(capacity.Diagnoses) != 2 {
		t.Fatalf("capacity=%#v", capacity)
	}
	for _, diagnosis := range capacity.Diagnoses {
		if diagnosis.Severity != SeverityUnknown || diagnosis.Evidence.Current != nil || diagnosis.Evidence.Limit != nil || diagnosis.Conclusion == "" {
			t.Fatalf("diagnosis=%#v", diagnosis)
		}
	}
}

func TestQueryServiceReadsTypedOwnerCapacityAndKeepsQueueKeysDistinct(t *testing.T) {
	now := time.Date(2026, 11, 30, 4, 45, 0, 0, time.UTC)
	capacityLabels := map[string]string{
		"owner": "plane", "service_name": "domainry-plane", "instance": "plane:8283", "key": "http_concurrency", "unit": "requests",
	}
	availabilityLabels := map[string]string{
		"owner": "plane", "service_name": "domainry-plane", "instance": "plane:8283", "kind": "capacity", "key": "http_concurrency", "availability": "available",
	}
	queueOne := map[string]string{"owner": "plane", "service_name": "domainry-plane", "instance": "plane:8283", "key": "bootstrap"}
	queueTwo := map[string]string{"owner": "plane", "service_name": "domainry-plane", "instance": "plane:8283", "key": "delivery"}
	queueOneState := map[string]string{"owner": "plane", "service_name": "domainry-plane", "instance": "plane:8283", "key": "bootstrap", "state": "growing"}
	queueTwoState := map[string]string{"owner": "plane", "service_name": "domainry-plane", "instance": "plane:8283", "key": "delivery", "state": "stable"}
	metrics := metricReaderStub{results: map[MetricQueryKey]InstantMetricResult{
		MetricOwnerCapacityAvailability:   {Samples: []MetricSample{{Labels: availabilityLabels, ObservedAt: now, Value: 1}}},
		MetricOwnerCapacityCurrent:        {Samples: []MetricSample{{Labels: capacityLabels, ObservedAt: now, Value: 96}}},
		MetricOwnerCapacityEffectiveLimit: {Samples: []MetricSample{{Labels: capacityLabels, ObservedAt: now, Value: 128}}},
		MetricOwnerCapacityHeadroom:       {Samples: []MetricSample{{Labels: capacityLabels, ObservedAt: now, Value: 32}}},
		MetricOwnerCapacityUtilization:    {Samples: []MetricSample{{Labels: capacityLabels, ObservedAt: now, Value: .75}}},
		MetricOwnerCapacityWaitRate:       {Samples: []MetricSample{{Labels: capacityLabels, ObservedAt: now, Value: 2}}},
		MetricOwnerCapacityWaitTimeRate:   {Samples: []MetricSample{{Labels: capacityLabels, ObservedAt: now, Value: .4}}},
		MetricOwnerCapacityGrowthRate:     {Samples: []MetricSample{{Labels: capacityLabels, ObservedAt: now, Value: .5}}},
		MetricQueueDepth: {Samples: []MetricSample{
			{Labels: queueOne, ObservedAt: now, Value: 2},
			{Labels: queueTwo, ObservedAt: now, Value: 3},
		}},
		MetricQueueOldestAge: {Samples: []MetricSample{
			{Labels: queueOne, ObservedAt: now, Value: 10},
			{Labels: queueTwo, ObservedAt: now, Value: 20},
		}},
		MetricQueueState: {Samples: []MetricSample{
			{Labels: queueOneState, ObservedAt: now, Value: 1},
			{Labels: queueTwoState, ObservedAt: now, Value: 1},
		}},
	}}
	service, err := NewQueryService(QueryDependencies{Metrics: metrics, Alerts: alertReaderStub{}, Traces: traceReaderStub{}, Logs: logReaderStub{}, Links: linkBuilderStub{}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	capacity := service.Capacity(context.Background())
	var plane *Diagnosis
	for index := range capacity.Diagnoses {
		if capacity.Diagnoses[index].Evidence.Owner == "plane" {
			plane = &capacity.Diagnoses[index]
			break
		}
	}
	if plane == nil || plane.Evidence.ResourceKind != "http_concurrency" || plane.Evidence.Current == nil || *plane.Evidence.Current != 96 || plane.Evidence.Limit == nil || *plane.Evidence.Limit != 128 || plane.Evidence.WaitRate == nil || *plane.Evidence.WaitRate != 2 || plane.Evidence.WaitTimeRateSeconds == nil || *plane.Evidence.WaitTimeRateSeconds != .4 || plane.Evidence.GrowthRate == nil || *plane.Evidence.GrowthRate != .5 {
		t.Fatalf("plane capacity=%#v", plane)
	}
	queues := service.Queues(context.Background())
	if len(queues.Queues) != 2 || queues.Queues[0].Key != "bootstrap" || queues.Queues[0].State != QueueStateGrowing || queues.Queues[1].Key != "delivery" || queues.Queues[1].State != QueueStateStable {
		t.Fatalf("queues=%#v", queues.Queues)
	}
	services := service.Services(context.Background())
	for _, item := range services.Items {
		if item.Owner == "plane" && (item.CapacityCount != 1 || item.QueueCount != 2 || item.AvailableCount != 3 || item.Severity != SeverityWarning) {
			t.Fatalf("plane services item=%#v", item)
		}
	}
}

func TestQueryServicePreservesUnknownQueueAvailabilityAndState(t *testing.T) {
	now := time.Date(2026, 11, 30, 6, 30, 0, 0, time.UTC)
	availability := map[string]string{
		"owner": "notification", "service_name": "domainry-notification", "instance": "notification:8098",
		"kind": "queue", "key": "delivery", "availability": "unknown",
	}
	metrics := metricReaderStub{results: map[MetricQueryKey]InstantMetricResult{
		MetricQueueAvailability: {Samples: []MetricSample{{Labels: availability, ObservedAt: now, Value: 1}}},
	}}
	service, err := NewQueryService(QueryDependencies{Metrics: metrics, Alerts: alertReaderStub{}, Traces: traceReaderStub{}, Logs: logReaderStub{}, Links: linkBuilderStub{}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	queues := service.Queues(context.Background())
	if len(queues.Queues) != 1 || queues.Queues[0].Owner != "notification" || queues.Queues[0].Key != "delivery" || queues.Queues[0].Availability != SignalUnknown || queues.Queues[0].State != QueueStateUnknown || queues.Queues[0].Depth != nil {
		t.Fatalf("queues=%#v", queues.Queues)
	}
}

func TestQueryServiceProjectsOnlyValidSourceOwnedControls(t *testing.T) {
	now := time.Date(2026, 11, 30, 8, 0, 0, 0, time.UTC)
	metrics := metricReaderStub{results: map[MetricQueryKey]InstantMetricResult{
		MetricOwnerControlInfo: {Availability: SignalAvailable, Samples: []MetricSample{
			{Labels: map[string]string{"owner": "scheduler", "module": "scheduler", "service_name": "domainry-runtime", "key": "redrive", "label": "Redrive Scheduler dead letters", "effect": "write", "risk": "high", "permission": "scheduler.operations.redrive"}, ObservedAt: now, Value: 1},
			{Labels: map[string]string{"owner": "agent", "module": "agent", "service_name": "domainry-runtime", "key": "pause", "label": "Pause Agent processing", "effect": "write", "risk": "medium", "permission": "agent.operations.pause"}, ObservedAt: now.Add(-time.Second), Value: 1},
			{Labels: map[string]string{"owner": "agent", "key": "retry", "label": "Unsafe", "effect": "read", "risk": "high", "permission": "agent.operations.retry"}, ObservedAt: now, Value: 1},
			{Labels: map[string]string{"owner": "agent", "key": "resume", "label": "Resume", "effect": "write", "risk": "medium", "permission": "bad permission"}, ObservedAt: now, Value: 1},
		}},
	}}
	service, err := NewQueryService(QueryDependencies{Metrics: metrics, Alerts: alertReaderStub{}, Traces: traceReaderStub{}, Logs: logReaderStub{}, Links: linkBuilderStub{}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	inventory := service.Controls(context.Background())
	if inventory.Availability != SignalAvailable || len(inventory.Controls) != 2 || inventory.Controls[0].Owner != "agent" || inventory.Controls[0].Key != "pause" || inventory.Controls[1].Owner != "scheduler" || inventory.Controls[1].Permission != "scheduler.operations.redrive" {
		t.Fatalf("controls=%#v", inventory)
	}
	services := service.Services(context.Background())
	for _, item := range services.Items {
		if item.Owner == "agent" && (item.ControlCount != 1 || item.AvailableCount != 1) {
			t.Fatalf("agent owner summary=%#v", item)
		}
	}
}

func TestQueryServiceKeepsMissingControlEvidenceUnknown(t *testing.T) {
	now := time.Date(2026, 11, 30, 8, 15, 0, 0, time.UTC)
	metrics := metricReaderStub{results: map[MetricQueryKey]InstantMetricResult{}, errors: map[MetricQueryKey]error{MetricOwnerControlInfo: errors.New("backend unavailable")}}
	service, err := NewQueryService(QueryDependencies{Metrics: metrics, Alerts: alertReaderStub{}, Traces: traceReaderStub{}, Logs: logReaderStub{}, Links: linkBuilderStub{}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	inventory := service.Controls(context.Background())
	if inventory.Availability != SignalUnknown || len(inventory.Controls) != 0 {
		t.Fatalf("controls=%#v", inventory)
	}
}

func TestOverviewPromotesGrowingQueueToWarning(t *testing.T) {
	now := time.Date(2026, 11, 30, 6, 45, 0, 0, time.UTC)
	labels := map[string]string{
		"owner": "agent", "service_name": "domainry-agent", "instance": "agent:8095", "key": "task",
	}
	stateLabels := map[string]string{
		"owner": "agent", "service_name": "domainry-agent", "instance": "agent:8095", "key": "task", "state": "growing",
	}
	metrics := metricReaderStub{results: map[MetricQueryKey]InstantMetricResult{
		MetricQueueDepth:          {Samples: []MetricSample{{Labels: labels, ObservedAt: now, Value: 7}}},
		MetricQueueArrivalRate:    {Samples: []MetricSample{{Labels: labels, ObservedAt: now, Value: 2}}},
		MetricQueueCompletionRate: {Samples: []MetricSample{{Labels: labels, ObservedAt: now, Value: 1}}},
		MetricQueueState:          {Samples: []MetricSample{{Labels: stateLabels, ObservedAt: now, Value: 1}}},
	}}
	service, err := NewQueryService(QueryDependencies{Metrics: metrics, Alerts: alertReaderStub{}, Traces: traceReaderStub{}, Logs: logReaderStub{}, Links: linkBuilderStub{}, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	overview := service.Overview(context.Background())
	if overview.Severity != SeverityWarning || !strings.Contains(overview.Conclusion, "agent / task") || !strings.Contains(overview.RootCause, "到达速率高于完成速率") {
		t.Fatalf("overview=%#v", overview)
	}
}
