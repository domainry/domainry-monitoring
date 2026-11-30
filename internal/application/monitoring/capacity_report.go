package monitoring

import (
	"context"
	"math"
	"sort"
	"strings"
	"time"
)

const (
	capacityReportWindow = 24 * time.Hour
	capacityReportStep   = 5 * time.Minute
)

type CapacityTrendState string

const (
	CapacityTrendRising  CapacityTrendState = "rising"
	CapacityTrendStable  CapacityTrendState = "stable"
	CapacityTrendFalling CapacityTrendState = "falling"
	CapacityTrendUnknown CapacityTrendState = "unknown"
)

type CapacityTrendPoint struct {
	ObservedAt       time.Time `json:"observed_at"`
	Current          *float64  `json:"current,omitempty"`
	Limit            *float64  `json:"limit,omitempty"`
	Headroom         *float64  `json:"headroom,omitempty"`
	UtilizationRatio *float64  `json:"utilization_ratio,omitempty"`
}

type CapacityDailyItem struct {
	Key                  string               `json:"key"`
	Owner                string               `json:"owner"`
	Service              string               `json:"service,omitempty"`
	Module               string               `json:"module,omitempty"`
	ResourceKind         string               `json:"resource_kind"`
	Unit                 string               `json:"unit,omitempty"`
	Availability         SignalAvailability   `json:"availability"`
	Trend                CapacityTrendState   `json:"trend"`
	SampleCount          int                  `json:"sample_count"`
	ExpectedSampleCount  int                  `json:"expected_sample_count"`
	CoverageRatio        float64              `json:"coverage_ratio"`
	Current              *float64             `json:"current,omitempty"`
	Limit                *float64             `json:"limit,omitempty"`
	PeakCurrent          *float64             `json:"peak_current,omitempty"`
	Change               *float64             `json:"change,omitempty"`
	GrowthPerHour        *float64             `json:"growth_per_hour,omitempty"`
	ExhaustionETASeconds *float64             `json:"exhaustion_eta_seconds,omitempty"`
	ExhaustionAt         *time.Time           `json:"exhaustion_at,omitempty"`
	Points               []CapacityTrendPoint `json:"points"`
}

type CapacityDailyReport struct {
	GeneratedAt              time.Time           `json:"generated_at"`
	WindowStart              time.Time           `json:"window_start"`
	WindowEnd                time.Time           `json:"window_end"`
	StepSeconds              int64               `json:"step_seconds"`
	Availability             SignalAvailability  `json:"availability"`
	RisingCount              int                 `json:"rising_count"`
	UnknownCount             int                 `json:"unknown_count"`
	PredictedExhaustionCount int                 `json:"predicted_exhaustion_count"`
	Items                    []CapacityDailyItem `json:"items"`
}

func (service *QueryService) CapacityReport(ctx context.Context) CapacityDailyReport {
	end := service.now().UTC()
	start := end.Add(-capacityReportWindow)
	report := CapacityDailyReport{
		GeneratedAt: end, WindowStart: start, WindowEnd: end, StepSeconds: int64(capacityReportStep / time.Second),
		Availability: SignalUnknown, Items: []CapacityDailyItem{},
	}
	current, err := service.metrics.Range(ctx, MetricOwnerCapacityCurrent, start, end, capacityReportStep)
	if err != nil || len(current.Series) == 0 {
		return report
	}
	effective, _ := service.metrics.Range(ctx, MetricOwnerCapacityEffectiveLimit, start, end, capacityReportStep)
	configured, _ := service.metrics.Range(ctx, MetricOwnerCapacityLimit, start, end, capacityReportStep)
	effectiveByIdentity := metricSeriesByIdentity(effective.Series)
	configuredByIdentity := metricSeriesByIdentity(configured.Series)
	expected := int(capacityReportWindow/capacityReportStep) + 1
	availableItems := 0
	staleItems := 0
	for _, series := range current.Series {
		identity := metricSeriesIdentity(series.Labels)
		limitSeries, hasLimit := effectiveByIdentity[identity]
		if !hasLimit || len(limitSeries.Samples) == 0 {
			limitSeries, hasLimit = configuredByIdentity[identity]
		}
		item := buildCapacityDailyItem(series, limitSeries, hasLimit, end, expected)
		report.Items = append(report.Items, item)
		switch item.Availability {
		case SignalAvailable:
			availableItems++
			if item.Trend == CapacityTrendRising {
				report.RisingCount++
			} else if item.Trend == CapacityTrendUnknown {
				report.UnknownCount++
			}
		case SignalStale:
			staleItems++
			report.UnknownCount++
		default:
			report.UnknownCount++
		}
		if item.ExhaustionETASeconds != nil {
			report.PredictedExhaustionCount++
		}
	}
	if len(report.Items) == 0 {
		return report
	}
	switch {
	case availableItems > 0:
		report.Availability = SignalAvailable
	case staleItems > 0:
		report.Availability = SignalStale
	}
	sort.Slice(report.Items, func(left, right int) bool {
		leftPredicted, rightPredicted := report.Items[left].ExhaustionETASeconds != nil, report.Items[right].ExhaustionETASeconds != nil
		if leftPredicted != rightPredicted {
			return leftPredicted
		}
		if report.Items[left].Owner != report.Items[right].Owner {
			return report.Items[left].Owner < report.Items[right].Owner
		}
		return report.Items[left].Key < report.Items[right].Key
	})
	return report
}

func buildCapacityDailyItem(currentSeries, limitSeries MetricSeries, hasLimit bool, end time.Time, expected int) CapacityDailyItem {
	labels := currentSeries.Labels
	owner := firstNonEmpty(labels["owner"], labels["exported_owner"], "unknown")
	key := firstNonEmpty(labels["key"], labels["resource_kind"], "capacity")
	item := CapacityDailyItem{
		Key: key, Owner: owner, Service: labels["service_name"], Module: labels["module"], ResourceKind: firstNonEmpty(labels["resource_kind"], key), Unit: labels["unit"],
		Availability: SignalUnknown, Trend: CapacityTrendUnknown, ExpectedSampleCount: expected, Points: []CapacityTrendPoint{},
	}
	limitByTime := map[int64]float64{}
	if hasLimit {
		for _, point := range limitSeries.Samples {
			limitByTime[point.ObservedAt.UTC().UnixNano()] = point.Value
		}
	}
	values := make([]MetricPoint, 0, len(currentSeries.Samples))
	for _, sample := range currentSeries.Samples {
		if number(sample.Value) == nil {
			continue
		}
		current := sample.Value
		point := CapacityTrendPoint{ObservedAt: sample.ObservedAt.UTC(), Current: number(current)}
		if limit, found := limitByTime[sample.ObservedAt.UTC().UnixNano()]; found && number(limit) != nil {
			point.Limit = number(limit)
			if limit >= 0 {
				headroom := math.Max(limit-current, 0)
				point.Headroom = number(headroom)
			}
			if limit > 0 {
				point.UtilizationRatio = number(current / limit)
			}
		}
		item.Points = append(item.Points, point)
		values = append(values, sample)
	}
	item.SampleCount = len(values)
	if expected > 0 {
		item.CoverageRatio = math.Min(float64(item.SampleCount)/float64(expected), 1)
	}
	if len(values) == 0 {
		return item
	}
	last := values[len(values)-1]
	item.Availability = SignalAvailable
	if end.Sub(last.ObservedAt) > 2*capacityReportStep {
		item.Availability = SignalStale
	}
	item.Current = number(last.Value)
	peak := values[0].Value
	for _, value := range values[1:] {
		peak = math.Max(peak, value.Value)
	}
	item.PeakCurrent = number(peak)
	if len(values) < 2 {
		return item
	}
	first := values[0]
	duration := last.ObservedAt.Sub(first.ObservedAt)
	if duration <= 0 {
		return item
	}
	change := last.Value - first.Value
	growthPerHour := change / duration.Hours()
	item.Change, item.GrowthPerHour = number(change), number(growthPerHour)
	stableThreshold := math.Max(math.Abs(peak)*0.01, 0.001)
	switch {
	case change > stableThreshold:
		item.Trend = CapacityTrendRising
	case change < -stableThreshold:
		item.Trend = CapacityTrendFalling
	default:
		item.Trend = CapacityTrendStable
	}
	lastPoint := item.Points[len(item.Points)-1]
	item.Limit = lastPoint.Limit
	if item.Availability != SignalAvailable || lastPoint.Limit == nil || !predictableCapacity(key, values, peak) {
		return item
	}
	limit := *lastPoint.Limit
	if limit <= 0 {
		return item
	}
	if last.Value >= limit {
		item.ExhaustionETASeconds = number(0)
		exhaustionAt := end
		item.ExhaustionAt = &exhaustionAt
		return item
	}
	growthPerSecond := change / duration.Seconds()
	if growthPerSecond <= 0 {
		return item
	}
	eta := (limit - last.Value) / growthPerSecond
	if eta < 0 || math.IsNaN(eta) || math.IsInf(eta, 0) || eta > float64(math.MaxInt64)/float64(time.Second) {
		return item
	}
	item.ExhaustionETASeconds = number(eta)
	exhaustionAt := end.Add(time.Duration(eta * float64(time.Second)))
	item.ExhaustionAt = &exhaustionAt
	return item
}

func predictableCapacity(key string, values []MetricPoint, peak float64) bool {
	lower := strings.ToLower(key)
	if !strings.Contains(lower, "storage") && !strings.Contains(lower, "disk") && !strings.Contains(lower, "artifact") {
		return false
	}
	if len(values) < 3 {
		return false
	}
	tolerance := math.Max(math.Abs(peak)*0.0001, 1e-9)
	nondecreasing := 0
	for index := 1; index < len(values); index++ {
		if values[index].Value+tolerance >= values[index-1].Value {
			nondecreasing++
		}
	}
	return float64(nondecreasing)/float64(len(values)-1) >= 0.8
}

func metricSeriesByIdentity(series []MetricSeries) map[string]MetricSeries {
	result := make(map[string]MetricSeries, len(series))
	for _, item := range series {
		result[metricSeriesIdentity(item.Labels)] = item
	}
	return result
}

func metricSeriesIdentity(labels map[string]string) string {
	keys := []string{"owner", "service_name", "runtime_id", "module", "instance", "resource_kind", "key", "queue", "queue_key"}
	var identity strings.Builder
	for _, key := range keys {
		identity.WriteString(key)
		identity.WriteByte('=')
		identity.WriteString(labels[key])
		identity.WriteByte(0)
	}
	return identity.String()
}
