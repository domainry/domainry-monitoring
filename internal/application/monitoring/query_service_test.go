package monitoring

import (
	"context"
	"errors"
	"testing"
	"time"
)

type metricReaderStub struct {
	results map[MetricQueryKey]InstantMetricResult
	errors  map[MetricQueryKey]error
}

func (stub metricReaderStub) Instant(_ context.Context, key MetricQueryKey, _ time.Time) (InstantMetricResult, error) {
	return stub.results[key], stub.errors[key]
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

type linkBuilderStub struct{}

func (linkBuilderStub) Trace(traceID string, start, end time.Time) (TraceLink, error) {
	return TraceLink{TraceID: traceID, StartedAt: start, EndedAt: end, GrafanaURL: "http://grafana/explore?fixed=1"}, nil
}

func TestQueryServiceBuildsCapacityAndTraceLinks(t *testing.T) {
	now := time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC)
	labels := map[string]string{"owner": "runtime", "module": "runtime", "service_name": "domainry-runtime", "instance": "runtime:8083"}
	queueLabels := map[string]string{"owner": "scheduler", "module": "scheduler", "service_name": "domainry-runtime", "instance": "runtime:8083", "queue": "scheduler.pending"}
	metrics := metricReaderStub{results: map[MetricQueryKey]InstantMetricResult{
		MetricProcessCapacityCurrent: {Samples: []MetricSample{{Labels: labels, ObservedAt: now, Value: 80}}},
		MetricProcessCapacityLimit:   {Samples: []MetricSample{{Labels: labels, ObservedAt: now, Value: 100}}},
		MetricDatabasePoolCurrent:    {Samples: []MetricSample{{Labels: labels, ObservedAt: now, Value: 5}}},
		MetricDatabasePoolLimit:      {Samples: []MetricSample{{Labels: labels, ObservedAt: now, Value: 20}}},
		MetricQueueDepth:             {Samples: []MetricSample{{Labels: queueLabels, ObservedAt: now, Value: 12}}},
		MetricQueueOldestAge:         {Samples: []MetricSample{{Labels: queueLabels, ObservedAt: now, Value: 35}}},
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
	if len(queues.Queues) != 1 || queues.Queues[0].Depth == nil || *queues.Queues[0].Depth != 12 || queues.Queues[0].OldestAgeSeconds == nil || *queues.Queues[0].OldestAgeSeconds != 35 {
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
	metrics := metricReaderStub{results: map[MetricQueryKey]InstantMetricResult{
		MetricOwnerCapacityAvailability:   {Samples: []MetricSample{{Labels: availabilityLabels, ObservedAt: now, Value: 1}}},
		MetricOwnerCapacityCurrent:        {Samples: []MetricSample{{Labels: capacityLabels, ObservedAt: now, Value: 96}}},
		MetricOwnerCapacityEffectiveLimit: {Samples: []MetricSample{{Labels: capacityLabels, ObservedAt: now, Value: 128}}},
		MetricOwnerCapacityHeadroom:       {Samples: []MetricSample{{Labels: capacityLabels, ObservedAt: now, Value: 32}}},
		MetricOwnerCapacityUtilization:    {Samples: []MetricSample{{Labels: capacityLabels, ObservedAt: now, Value: .75}}},
		MetricQueueDepth: {Samples: []MetricSample{
			{Labels: queueOne, ObservedAt: now, Value: 2},
			{Labels: queueTwo, ObservedAt: now, Value: 3},
		}},
		MetricQueueOldestAge: {Samples: []MetricSample{
			{Labels: queueOne, ObservedAt: now, Value: 10},
			{Labels: queueTwo, ObservedAt: now, Value: 20},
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
	if plane == nil || plane.Evidence.ResourceKind != "http_concurrency" || plane.Evidence.Current == nil || *plane.Evidence.Current != 96 || plane.Evidence.Limit == nil || *plane.Evidence.Limit != 128 {
		t.Fatalf("plane capacity=%#v", plane)
	}
	queues := service.Queues(context.Background())
	if len(queues.Queues) != 2 || queues.Queues[0].Key != "bootstrap" || queues.Queues[1].Key != "delivery" {
		t.Fatalf("queues=%#v", queues.Queues)
	}
	services := service.Services(context.Background())
	for _, item := range services.Items {
		if item.Owner == "plane" && (item.CapacityCount != 1 || item.QueueCount != 2 || item.AvailableCount != 3) {
			t.Fatalf("plane services item=%#v", item)
		}
	}
}
