package monitoring

import (
	"errors"
	"testing"
	"time"
)

func newCapacityReportService(t *testing.T, now time.Time, metrics metricReaderStub) *QueryService {
	t.Helper()
	service, err := NewQueryService(QueryDependencies{
		Metrics: metrics,
		Alerts:  alertReaderStub{},
		Traces:  traceReaderStub{},
		Logs:    logReaderStub{},
		Links:   linkBuilderStub{},
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

func TestCapacityReportBuildsGrowthAndExhaustionFromObservedSamples(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	labels := map[string]string{"owner": "report", "service_name": "domainry-runtime", "module": "report", "key": "snapshot_storage", "resource_kind": "storage", "unit": "bytes"}
	times := []time.Time{now.Add(-2 * time.Hour), now.Add(-time.Hour), now}
	current := MetricSeries{Labels: labels, Samples: []MetricPoint{{ObservedAt: times[0], Value: 100}, {ObservedAt: times[1], Value: 110}, {ObservedAt: times[2], Value: 120}}}
	limit := MetricSeries{Labels: labels, Samples: []MetricPoint{{ObservedAt: times[0], Value: 200}, {ObservedAt: times[1], Value: 200}, {ObservedAt: times[2], Value: 200}}}
	service := newCapacityReportService(t, now, metricReaderStub{ranges: map[MetricQueryKey]RangeMetricResult{
		MetricOwnerCapacityCurrent:        {Availability: SignalAvailable, Series: []MetricSeries{current}},
		MetricOwnerCapacityEffectiveLimit: {Availability: SignalAvailable, Series: []MetricSeries{limit}},
	}})

	report := service.CapacityReport(t.Context())
	if report.Availability != SignalAvailable || report.RisingCount != 1 || report.PredictedExhaustionCount != 1 || len(report.Items) != 1 {
		t.Fatalf("report=%#v", report)
	}
	item := report.Items[0]
	if item.Owner != "report" || item.Trend != CapacityTrendRising || item.Current == nil || *item.Current != 120 || item.Limit == nil || *item.Limit != 200 || item.GrowthPerHour == nil || *item.GrowthPerHour != 10 || item.ExhaustionETASeconds == nil || *item.ExhaustionETASeconds != 8*60*60 || len(item.Points) != 3 {
		t.Fatalf("item=%#v", item)
	}
}

func TestCapacityReportKeepsMissingSeriesUnknownWithoutZeroPoints(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	service := newCapacityReportService(t, now, metricReaderStub{
		ranges: map[MetricQueryKey]RangeMetricResult{},
		errors: map[MetricQueryKey]error{MetricOwnerCapacityCurrent: errors.New("prometheus unavailable")},
	})

	report := service.CapacityReport(t.Context())
	if report.Availability != SignalUnknown || len(report.Items) != 0 || report.RisingCount != 0 || report.PredictedExhaustionCount != 0 {
		t.Fatalf("report=%#v", report)
	}
}

func TestCapacityReportDoesNotInventLimitOrPredictionForMissingLimitSamples(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	labels := map[string]string{"owner": "audit", "service_name": "domainry-runtime", "key": "event_storage", "unit": "bytes"}
	current := MetricSeries{Labels: labels, Samples: []MetricPoint{{ObservedAt: now.Add(-time.Hour), Value: 10}, {ObservedAt: now, Value: 20}}}
	service := newCapacityReportService(t, now, metricReaderStub{ranges: map[MetricQueryKey]RangeMetricResult{
		MetricOwnerCapacityCurrent: {Availability: SignalAvailable, Series: []MetricSeries{current}},
	}})

	item := service.CapacityReport(t.Context()).Items[0]
	if item.Limit != nil || item.ExhaustionETASeconds != nil || item.ExhaustionAt != nil || item.Points[0].Limit != nil || item.Points[0].Headroom != nil || item.Points[0].UtilizationRatio != nil {
		t.Fatalf("missing limit was synthesized: %#v", item)
	}
}

func TestCapacityReportMarksAllStaleSeriesStale(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	series := MetricSeries{Labels: map[string]string{"owner": "runtime", "key": "http_concurrency"}, Samples: []MetricPoint{{ObservedAt: now.Add(-time.Hour), Value: 4}}}
	service := newCapacityReportService(t, now, metricReaderStub{ranges: map[MetricQueryKey]RangeMetricResult{
		MetricOwnerCapacityCurrent: {Availability: SignalAvailable, Series: []MetricSeries{series}},
	}})

	report := service.CapacityReport(t.Context())
	if report.Availability != SignalStale || report.UnknownCount != 1 || len(report.Items) != 1 || report.Items[0].Availability != SignalStale {
		t.Fatalf("report=%#v", report)
	}
}
