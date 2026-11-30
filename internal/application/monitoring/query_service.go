package monitoring

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

var controlStableKey = regexp.MustCompile(`^[a-z][a-z0-9_-]*(?:\.[a-z][a-z0-9_-]*)*$`)

type MetricReader interface {
	Instant(context.Context, MetricQueryKey, time.Time) (InstantMetricResult, error)
	Range(context.Context, MetricQueryKey, time.Time, time.Time, time.Duration) (RangeMetricResult, error)
}

type AlertReader interface {
	Active(context.Context) ([]AlertView, error)
}

type TraceReader interface {
	Search(context.Context, TraceSearch) (TraceSearchResult, error)
	Trace(context.Context, string, time.Time, time.Time) (ExecutionTrace, error)
}

type LogReader interface {
	TraceLogs(context.Context, string, time.Time, time.Time, int) ([]TraceLog, error)
}

type TraceLinkBuilder interface {
	Trace(string, time.Time, time.Time) (TraceLink, error)
}

type QueryService struct {
	metrics MetricReader
	alerts  AlertReader
	traces  TraceReader
	logs    LogReader
	links   TraceLinkBuilder
	now     func() time.Time
}

type QueryDependencies struct {
	Metrics MetricReader
	Alerts  AlertReader
	Traces  TraceReader
	Logs    LogReader
	Links   TraceLinkBuilder
	Now     func() time.Time
}

func NewQueryService(dependencies QueryDependencies) (*QueryService, error) {
	if dependencies.Metrics == nil || dependencies.Alerts == nil || dependencies.Traces == nil || dependencies.Logs == nil || dependencies.Links == nil {
		return nil, errors.New("monitoring query dependencies are incomplete")
	}
	now := dependencies.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &QueryService{metrics: dependencies.Metrics, alerts: dependencies.Alerts, traces: dependencies.Traces, logs: dependencies.Logs, links: dependencies.Links, now: now}, nil
}

type CapacitySnapshot struct {
	GeneratedAt time.Time   `json:"generated_at"`
	Diagnoses   []Diagnosis `json:"diagnoses"`
}

type PipelineSignal struct {
	Key          string             `json:"key"`
	Label        string             `json:"label"`
	Availability SignalAvailability `json:"availability"`
	Detail       string             `json:"detail"`
	ObservedAt   time.Time          `json:"observed_at,omitempty,omitzero"`
}

type Overview struct {
	GeneratedAt  time.Time        `json:"generated_at"`
	Severity     Severity         `json:"severity"`
	Conclusion   string           `json:"conclusion"`
	RootCause    string           `json:"root_cause"`
	Impact       string           `json:"impact"`
	Capacities   []Diagnosis      `json:"capacities"`
	Queues       []QueueEvidence  `json:"queues"`
	ActiveAlerts []AlertView      `json:"active_alerts"`
	FailedTraces []TraceSummary   `json:"failed_traces"`
	Pipeline     []PipelineSignal `json:"pipeline"`
}

type QueueState string

const (
	QueueStateConverging    QueueState = "converging"
	QueueStateStable        QueueState = "stable"
	QueueStateGrowing       QueueState = "growing"
	QueueStateNotConverging QueueState = "not_converging"
	QueueStateUnknown       QueueState = "unknown"
)

type QueueEvidence struct {
	Key              string             `json:"key"`
	Owner            string             `json:"owner"`
	Service          string             `json:"service,omitempty"`
	Module           string             `json:"module,omitempty"`
	Availability     SignalAvailability `json:"availability"`
	ObservedAt       time.Time          `json:"observed_at,omitempty,omitzero"`
	Depth            *float64           `json:"depth,omitempty"`
	OldestAgeSeconds *float64           `json:"oldest_age_seconds,omitempty"`
	ArrivalRate      *float64           `json:"arrival_rate,omitempty"`
	CompletionRate   *float64           `json:"completion_rate,omitempty"`
	DrainETASeconds  *float64           `json:"drain_eta_seconds,omitempty"`
	State            QueueState         `json:"state"`
}

type QueueSnapshot struct {
	GeneratedAt time.Time       `json:"generated_at"`
	Queues      []QueueEvidence `json:"queues"`
}

type OwnerSummary struct {
	Key            string   `json:"key"`
	Owner          string   `json:"owner"`
	Service        string   `json:"service,omitempty"`
	Module         string   `json:"module,omitempty"`
	Severity       Severity `json:"severity"`
	CapacityCount  int      `json:"capacity_count"`
	QueueCount     int      `json:"queue_count"`
	ControlCount   int      `json:"control_count"`
	AvailableCount int      `json:"available_count"`
}

type OwnerInventory struct {
	GeneratedAt time.Time      `json:"generated_at"`
	Items       []OwnerSummary `json:"items"`
}

type ControlEvidence struct {
	Key          string             `json:"key"`
	Owner        string             `json:"owner"`
	Service      string             `json:"service,omitempty"`
	Module       string             `json:"module,omitempty"`
	Label        string             `json:"label"`
	Effect       string             `json:"effect"`
	Risk         string             `json:"risk"`
	Permission   string             `json:"permission"`
	ObservedAt   time.Time          `json:"observed_at,omitempty,omitzero"`
	Availability SignalAvailability `json:"availability"`
}

type ControlInventory struct {
	GeneratedAt      time.Time          `json:"generated_at"`
	Availability     SignalAvailability `json:"availability"`
	ExecutionEnabled bool               `json:"execution_enabled"`
	Controls         []ControlEvidence  `json:"controls"`
}

type PipelineSnapshot struct {
	GeneratedAt time.Time        `json:"generated_at"`
	Signals     []PipelineSignal `json:"signals"`
}

func (service *QueryService) Capacity(ctx context.Context) CapacitySnapshot {
	now := service.now().UTC()
	diagnoses := service.ownerCapacityDiagnoses(ctx, now)
	definitions := []struct {
		key          string
		kind         string
		owner        string
		currentQuery MetricQueryKey
		limitQuery   MetricQueryKey
	}{
		{key: "runtime_process", kind: "process_concurrency", owner: "runtime", currentQuery: MetricProcessCapacityCurrent, limitQuery: MetricProcessCapacityLimit},
		{key: "runtime_database_pool", kind: "database_pool", owner: "runtime", currentQuery: MetricDatabasePoolCurrent, limitQuery: MetricDatabasePoolLimit},
	}
	if !hasOwnerCapacity(diagnoses, "runtime") {
		for _, definition := range definitions {
			current, currentErr := service.metrics.Instant(ctx, definition.currentQuery, now)
			limit, limitErr := service.metrics.Instant(ctx, definition.limitQuery, now)
			diagnoses = append(diagnoses, diagnoseMetricPair(now, definition.key, definition.kind, definition.owner, current, limit, errors.Join(currentErr, limitErr))...)
		}
	}
	sort.Slice(diagnoses, func(left, right int) bool {
		leftRank, rightRank := severityRank(diagnoses[left].Severity), severityRank(diagnoses[right].Severity)
		if leftRank != rightRank {
			return leftRank > rightRank
		}
		return diagnoses[left].Evidence.Key < diagnoses[right].Evidence.Key
	})
	return CapacitySnapshot{GeneratedAt: now, Diagnoses: diagnoses}
}

func (service *QueryService) ownerCapacityDiagnoses(ctx context.Context, now time.Time) []Diagnosis {
	queryKeys := []MetricQueryKey{
		MetricOwnerCapacityAvailability,
		MetricOwnerCapacityCurrent,
		MetricOwnerCapacityLimit,
		MetricOwnerCapacityEffectiveLimit,
		MetricOwnerCapacityHeadroom,
		MetricOwnerCapacityUtilization,
		MetricOwnerCapacityArrivalRate,
		MetricOwnerCapacityCompletionRate,
		MetricOwnerCapacityBacklog,
		MetricOwnerCapacityOldestAge,
		MetricOwnerCapacityWaitRate,
		MetricOwnerCapacityWaitTimeRate,
		MetricOwnerCapacityGrowthRate,
		MetricOwnerCapacityDrainETA,
		MetricOwnerCapacityExhaustionETA,
	}
	indexed := make(map[MetricQueryKey]map[string]MetricSample, len(queryKeys))
	identities := map[string]struct{}{}
	var queryErr error
	for _, queryKey := range queryKeys {
		result, err := service.metrics.Instant(ctx, queryKey, now)
		if err != nil {
			queryErr = errors.Join(queryErr, err)
			continue
		}
		indexed[queryKey] = metricSamplesByIdentity(result.Samples)
		for identity := range indexed[queryKey] {
			identities[identity] = struct{}{}
		}
	}
	if len(identities) == 0 {
		if queryErr != nil {
			return []Diagnosis{DiagnoseCapacity(now, CapacityEvidence{Key: "owner_capacities", Owner: "unknown", ResourceKind: "capacity", Availability: SignalUnknown})}
		}
		return nil
	}
	ordered := make([]string, 0, len(identities))
	for identity := range identities {
		ordered = append(ordered, identity)
	}
	sort.Strings(ordered)
	diagnoses := make([]Diagnosis, 0, len(ordered))
	for _, identity := range ordered {
		labels, observedAt := ownerCapacityIdentity(indexed, queryKeys, identity)
		owner := firstNonEmpty(labels["owner"], "unknown")
		capacityKey := firstNonEmpty(labels["key"], "capacity")
		evidenceKey := capacityKey
		if serviceName := labels["service_name"]; serviceName != "" {
			evidenceKey += ":" + serviceName
		}
		if instance := labels["instance"]; instance != "" {
			evidenceKey += ":" + instance
		}
		availability := SignalUnknown
		if sample, found := indexed[MetricOwnerCapacityAvailability][identity]; found {
			availability = signalAvailability(sample.Labels["availability"])
		} else if _, found := indexed[MetricOwnerCapacityCurrent][identity]; found {
			availability = SignalAvailable
		}
		effectiveLimit := sampleNumber(indexed[MetricOwnerCapacityEffectiveLimit], identity)
		if effectiveLimit == nil {
			effectiveLimit = sampleNumber(indexed[MetricOwnerCapacityLimit], identity)
		}
		evidence := CapacityEvidence{
			Key: evidenceKey, Owner: owner, Service: labels["service_name"], Module: labels["module"], ResourceKind: capacityKey,
			Availability: availability, ObservedAt: observedAt, Freshness: time.Minute,
			Current: sampleNumber(indexed[MetricOwnerCapacityCurrent], identity), Limit: effectiveLimit,
			Headroom:             sampleNumber(indexed[MetricOwnerCapacityHeadroom], identity),
			UtilizationRatio:     sampleNumber(indexed[MetricOwnerCapacityUtilization], identity),
			ArrivalRate:          sampleNumber(indexed[MetricOwnerCapacityArrivalRate], identity),
			CompletionRate:       sampleNumber(indexed[MetricOwnerCapacityCompletionRate], identity),
			Backlog:              sampleNumber(indexed[MetricOwnerCapacityBacklog], identity),
			OldestAgeSeconds:     sampleNumber(indexed[MetricOwnerCapacityOldestAge], identity),
			WaitRate:             sampleNumber(indexed[MetricOwnerCapacityWaitRate], identity),
			WaitTimeRateSeconds:  sampleNumber(indexed[MetricOwnerCapacityWaitTimeRate], identity),
			GrowthRate:           sampleNumber(indexed[MetricOwnerCapacityGrowthRate], identity),
			DrainETASeconds:      sampleNumber(indexed[MetricOwnerCapacityDrainETA], identity),
			ExhaustionETASeconds: sampleNumber(indexed[MetricOwnerCapacityExhaustionETA], identity),
		}
		diagnoses = append(diagnoses, DiagnoseCapacity(now, evidence))
	}
	return diagnoses
}

func ownerCapacityIdentity(indexed map[MetricQueryKey]map[string]MetricSample, queryKeys []MetricQueryKey, identity string) (map[string]string, time.Time) {
	labels := map[string]string{}
	var observedAt time.Time
	for _, queryKey := range queryKeys {
		sample, found := indexed[queryKey][identity]
		if !found {
			continue
		}
		if len(labels) == 0 {
			labels = sample.Labels
		}
		if observedAt.IsZero() || sample.ObservedAt.Before(observedAt) {
			observedAt = sample.ObservedAt
		}
	}
	return labels, observedAt
}

func sampleNumber(samples map[string]MetricSample, identity string) *float64 {
	sample, found := samples[identity]
	if !found {
		return nil
	}
	return number(sample.Value)
}

func signalAvailability(value string) SignalAvailability {
	switch SignalAvailability(value) {
	case SignalAvailable, SignalUnknown, SignalStale, SignalNotConfigured:
		return SignalAvailability(value)
	default:
		return SignalUnknown
	}
}

func hasOwnerCapacity(diagnoses []Diagnosis, owner string) bool {
	for _, diagnosis := range diagnoses {
		if diagnosis.Evidence.Owner == owner {
			return true
		}
	}
	return false
}

func diagnoseMetricPair(now time.Time, key, kind, owner string, current, limit InstantMetricResult, queryErr error) []Diagnosis {
	if queryErr != nil {
		return []Diagnosis{DiagnoseCapacity(now, CapacityEvidence{Key: key, Owner: owner, ResourceKind: kind, Availability: SignalUnknown})}
	}
	currentByIdentity := metricSamplesByIdentity(current.Samples)
	limitByIdentity := metricSamplesByIdentity(limit.Samples)
	identities := make([]string, 0, len(currentByIdentity))
	for identity := range currentByIdentity {
		identities = append(identities, identity)
	}
	sort.Strings(identities)
	if len(identities) == 0 {
		return []Diagnosis{DiagnoseCapacity(now, CapacityEvidence{Key: key, Owner: owner, ResourceKind: kind, Availability: SignalUnknown})}
	}
	result := make([]Diagnosis, 0, len(identities))
	for _, identity := range identities {
		currentSample := currentByIdentity[identity]
		limitSample, hasLimit := limitByIdentity[identity]
		evidenceOwner := firstNonEmpty(currentSample.Labels["owner"], owner)
		evidenceService := currentSample.Labels["service_name"]
		evidenceKey := key
		if evidenceService != "" {
			evidenceKey += ":" + evidenceService
		}
		if instance := currentSample.Labels["instance"]; instance != "" {
			evidenceKey += ":" + instance
		}
		evidence := CapacityEvidence{
			Key: evidenceKey, Owner: evidenceOwner, Service: evidenceService, Module: currentSample.Labels["module"], ResourceKind: kind, Availability: SignalAvailable,
			ObservedAt: currentSample.ObservedAt, Freshness: time.Minute, Current: number(currentSample.Value),
		}
		if hasLimit {
			evidence.Limit = number(limitSample.Value)
			if limitSample.ObservedAt.Before(evidence.ObservedAt) {
				evidence.ObservedAt = limitSample.ObservedAt
			}
		}
		result = append(result, DiagnoseCapacity(now, evidence))
	}
	return result
}

func metricSamplesByIdentity(samples []MetricSample) map[string]MetricSample {
	result := make(map[string]MetricSample, len(samples))
	for _, sample := range samples {
		keys := []string{"owner", "service_name", "runtime_id", "module", "instance", "resource_kind", "key", "queue", "queue_key"}
		var identity strings.Builder
		for _, key := range keys {
			identity.WriteString(key)
			identity.WriteByte('=')
			identity.WriteString(sample.Labels[key])
			identity.WriteByte(0)
		}
		result[identity.String()] = sample
	}
	return result
}

func (service *QueryService) Queues(ctx context.Context) QueueSnapshot {
	now := service.now().UTC()
	queryKeys := []MetricQueryKey{
		MetricQueueAvailability,
		MetricQueueState,
		MetricQueueDepth,
		MetricQueueOldestAge,
		MetricQueueArrivalRate,
		MetricQueueCompletionRate,
		MetricQueueDrainETA,
	}
	indexed := make(map[MetricQueryKey]map[string]MetricSample, len(queryKeys))
	identitySet := map[string]struct{}{}
	for _, queryKey := range queryKeys {
		result, err := service.metrics.Instant(ctx, queryKey, now)
		if err != nil {
			continue
		}
		indexed[queryKey] = metricSamplesByIdentity(result.Samples)
		for identity := range indexed[queryKey] {
			identitySet[identity] = struct{}{}
		}
	}
	identities := make([]string, 0, len(identitySet))
	for identity := range identitySet {
		identities = append(identities, identity)
	}
	sort.Strings(identities)
	queues := make([]QueueEvidence, 0, len(identities))
	for _, identity := range identities {
		labels, observedAt := ownerCapacityIdentity(indexed, queryKeys, identity)
		availability := SignalUnknown
		if sample, found := indexed[MetricQueueAvailability][identity]; found {
			availability = signalAvailability(sample.Labels["availability"])
		} else if _, found := indexed[MetricQueueDepth][identity]; found {
			availability = SignalAvailable
		}
		state := QueueStateUnknown
		if sample, found := indexed[MetricQueueState][identity]; found {
			state = queueState(sample.Labels["state"])
		}
		queues = append(queues, QueueEvidence{
			Key:   firstNonEmpty(labels["key"], labels["queue"], labels["queue_key"], "queue"),
			Owner: firstNonEmpty(labels["owner"], "unknown"), Service: labels["service_name"], Module: labels["module"],
			Availability: availability, ObservedAt: observedAt, State: state,
			Depth:            sampleNumber(indexed[MetricQueueDepth], identity),
			OldestAgeSeconds: sampleNumber(indexed[MetricQueueOldestAge], identity),
			ArrivalRate:      sampleNumber(indexed[MetricQueueArrivalRate], identity),
			CompletionRate:   sampleNumber(indexed[MetricQueueCompletionRate], identity),
			DrainETASeconds:  sampleNumber(indexed[MetricQueueDrainETA], identity),
		})
	}
	if len(queues) == 0 {
		queues = append(queues, QueueEvidence{Key: "queues", Owner: "unknown", Availability: SignalUnknown, State: QueueStateUnknown})
	}
	sort.SliceStable(queues, func(left, right int) bool {
		leftRank, rightRank := severityRank(queueSeverity(queues[left])), severityRank(queueSeverity(queues[right]))
		if leftRank != rightRank {
			return leftRank > rightRank
		}
		if queues[left].Owner != queues[right].Owner {
			return queues[left].Owner < queues[right].Owner
		}
		return queues[left].Key < queues[right].Key
	})
	return QueueSnapshot{GeneratedAt: now, Queues: queues}
}

func queueState(value string) QueueState {
	switch QueueState(value) {
	case QueueStateConverging, QueueStateStable, QueueStateGrowing, QueueStateNotConverging:
		return QueueState(value)
	default:
		return QueueStateUnknown
	}
}

func queueSeverity(queue QueueEvidence) Severity {
	if queue.Availability != SignalAvailable || queue.State == QueueStateUnknown {
		return SeverityUnknown
	}
	switch queue.State {
	case QueueStateNotConverging:
		return SeverityCritical
	case QueueStateGrowing:
		return SeverityWarning
	default:
		return SeverityNormal
	}
}

func (service *QueryService) Services(ctx context.Context) OwnerInventory {
	return service.ownerInventory(ctx, false)
}

func (service *QueryService) Modules(ctx context.Context) OwnerInventory {
	return service.ownerInventory(ctx, true)
}

func (service *QueryService) Controls(ctx context.Context) ControlInventory {
	now := service.now().UTC()
	result, err := service.metrics.Instant(ctx, MetricOwnerControlInfo, now)
	if err != nil {
		return ControlInventory{GeneratedAt: now, Availability: SignalUnknown, Controls: []ControlEvidence{}}
	}
	controls := make([]ControlEvidence, 0, len(result.Samples))
	for _, sample := range result.Samples {
		labels := sample.Labels
		if sample.Value != 1 || !validControlLabels(labels) {
			continue
		}
		controls = append(controls, ControlEvidence{
			Key: labels["key"], Owner: labels["owner"], Service: labels["service_name"], Module: labels["module"],
			Label: strings.TrimSpace(labels["label"]), Effect: labels["effect"], Risk: labels["risk"], Permission: labels["permission"],
			ObservedAt: sample.ObservedAt, Availability: SignalAvailable,
		})
	}
	sort.Slice(controls, func(left, right int) bool {
		if controls[left].Owner != controls[right].Owner {
			return controls[left].Owner < controls[right].Owner
		}
		if controls[left].Key != controls[right].Key {
			return controls[left].Key < controls[right].Key
		}
		return controls[left].Service < controls[right].Service
	})
	availability := result.Availability
	if len(controls) == 0 {
		availability = SignalUnknown
	}
	return ControlInventory{GeneratedAt: now, Availability: availability, Controls: controls}
}

func validControlLabels(labels map[string]string) bool {
	label := strings.TrimSpace(labels["label"])
	if !controlStableKey.MatchString(labels["owner"]) || !controlStableKey.MatchString(labels["key"]) ||
		!controlStableKey.MatchString(labels["permission"]) || label == "" || len(label) > 96 ||
		strings.IndexFunc(label, unicode.IsControl) >= 0 || labels["effect"] != "write" {
		return false
	}
	if labels["risk"] != "low" && labels["risk"] != "medium" && labels["risk"] != "high" {
		return false
	}
	for _, optional := range []string{"module", "service_name"} {
		if labels[optional] != "" && !controlStableKey.MatchString(labels[optional]) {
			return false
		}
	}
	return true
}

func (service *QueryService) ownerInventory(ctx context.Context, byModule bool) OwnerInventory {
	capacity := service.Capacity(ctx)
	queues := service.Queues(ctx)
	controls := service.Controls(ctx)
	items := map[string]*OwnerSummary{}
	ensure := func(owner, serviceName, module string) *OwnerSummary {
		group := serviceName
		if byModule {
			group = module
		}
		group = firstNonEmpty(group, owner, "unknown")
		key := group + "\x00" + owner
		if items[key] == nil {
			items[key] = &OwnerSummary{Key: group, Owner: owner, Service: serviceName, Module: module, Severity: SeverityNormal}
		}
		return items[key]
	}
	for _, diagnosis := range capacity.Diagnoses {
		evidence := diagnosis.Evidence
		item := ensure(evidence.Owner, evidence.Service, evidence.Module)
		item.CapacityCount++
		if evidence.Availability == SignalAvailable {
			item.AvailableCount++
		}
		if severityRank(diagnosis.Severity) > severityRank(item.Severity) {
			item.Severity = diagnosis.Severity
		}
	}
	for _, queue := range queues.Queues {
		item := ensure(queue.Owner, queue.Service, queue.Module)
		item.QueueCount++
		if queue.Availability == SignalAvailable {
			item.AvailableCount++
		}
		if queueSeverity := queueSeverity(queue); severityRank(queueSeverity) > severityRank(item.Severity) {
			item.Severity = queueSeverity
		}
	}
	for _, control := range controls.Controls {
		item := ensure(control.Owner, control.Service, control.Module)
		item.ControlCount++
		if control.Availability == SignalAvailable {
			item.AvailableCount++
		}
	}
	result := make([]OwnerSummary, 0, len(items))
	for _, item := range items {
		result = append(result, *item)
	}
	sort.Slice(result, func(left, right int) bool {
		if result[left].Key != result[right].Key {
			return result[left].Key < result[right].Key
		}
		return result[left].Owner < result[right].Owner
	})
	return OwnerInventory{GeneratedAt: capacity.GeneratedAt, Items: result}
}

func (service *QueryService) Alerts(ctx context.Context) ([]AlertView, error) {
	alerts, err := service.alerts.Active(ctx)
	if err != nil {
		return nil, errors.New("active alerts unavailable")
	}
	return alerts, nil
}

func (service *QueryService) SearchTraces(ctx context.Context, search TraceSearch) (TraceSearchResult, error) {
	result, err := service.traces.Search(ctx, search)
	if err != nil {
		return TraceSearchResult{}, errors.New("trace evidence unavailable")
	}
	for index := range result.Traces {
		trace := &result.Traces[index]
		start := trace.StartedAt
		end := start.Add(5 * time.Minute)
		if trace.DurationKnown {
			duration := time.Duration(trace.DurationMillis * float64(time.Millisecond))
			if duration < time.Millisecond {
				duration = time.Millisecond
			}
			end = start.Add(duration)
		}
		link, linkErr := service.links.Trace(trace.TraceID, start, end)
		if linkErr == nil {
			trace.GrafanaURL = link.GrafanaURL
		}
	}
	return result, nil
}

func (service *QueryService) CompareTraces(ctx context.Context, leftTraceID, rightTraceID string) (TraceComparison, error) {
	left, err := service.traces.Trace(ctx, leftTraceID, time.Time{}, time.Time{})
	if err != nil {
		return TraceComparison{}, errors.New("left trace evidence unavailable")
	}
	right, err := service.traces.Trace(ctx, rightTraceID, time.Time{}, time.Time{})
	if err != nil {
		return TraceComparison{}, errors.New("right trace evidence unavailable")
	}
	leftAnalysis, rightAnalysis := analyzeExecutionTrace(left), analyzeExecutionTrace(right)
	return TraceComparison{
		GeneratedAt: service.now().UTC(), Left: leftAnalysis, Right: rightAnalysis,
		Delta: TraceComparisonDelta{
			DurationMillis: floatDelta(leftAnalysis.DurationMillis, rightAnalysis.DurationMillis),
			SpanCount:      rightAnalysis.SpanCount - leftAnalysis.SpanCount,
			ModelCallCount: rightAnalysis.ModelCallCount - leftAnalysis.ModelCallCount,
			ToolCallCount:  rightAnalysis.ToolCallCount - leftAnalysis.ToolCallCount,
			InputTokens:    intDelta(leftAnalysis.InputTokens, rightAnalysis.InputTokens),
			OutputTokens:   intDelta(leftAnalysis.OutputTokens, rightAnalysis.OutputTokens),
			TotalTokens:    intDelta(leftAnalysis.TotalTokens, rightAnalysis.TotalTokens),
			CostUSD:        floatPointerDelta(leftAnalysis.CostUSD, rightAnalysis.CostUSD),
			FirstTokenMS:   floatPointerDelta(leftAnalysis.FirstTokenMillisAvg, rightAnalysis.FirstTokenMillisAvg),
		},
	}, nil
}

func (service *QueryService) ExecutionTimeline(ctx context.Context, search TraceSearch) (ExecutionTimeline, error) {
	kind, key := "", ""
	if strings.TrimSpace(search.ThreadID) != "" && strings.TrimSpace(search.ExecutionID) == "" {
		kind, key = "thread", strings.TrimSpace(search.ThreadID)
	} else if strings.TrimSpace(search.ExecutionID) != "" && strings.TrimSpace(search.ThreadID) == "" && strings.TrimSpace(search.Owner) != "" {
		kind, key = "owner_execution", strings.TrimSpace(search.ExecutionID)
	} else {
		return ExecutionTimeline{}, errors.New("execution aggregation requires one exact thread or owner execution")
	}
	result, err := service.SearchTraces(ctx, search)
	if err != nil {
		return ExecutionTimeline{}, err
	}
	timeline := ExecutionTimeline{
		GeneratedAt: service.now().UTC(), AggregationKind: kind, AggregationKey: key,
		Owner: strings.TrimSpace(search.Owner), ThreadID: strings.TrimSpace(search.ThreadID),
		Availability: SignalUnknown, Analyses: []TraceAnalysis{}, Traces: result.Traces,
	}
	if len(result.Traces) == 0 {
		return timeline, nil
	}
	timeline.Availability = SignalAvailable
	for _, summary := range result.Traces {
		trace, traceErr := service.traces.Trace(ctx, summary.TraceID, time.Time{}, time.Time{})
		if traceErr != nil {
			return ExecutionTimeline{}, errors.New("execution trace evidence unavailable")
		}
		analysis := analyzeExecutionTrace(trace)
		timeline.Analyses = append(timeline.Analyses, analysis)
		if analysis.Status == TraceStatusError {
			timeline.ErrorCount++
		}
	}
	timeline.TraceCount = len(timeline.Analyses)
	timeline.TotalDurationMillis = sumTraceFloat(timeline.Analyses, func(item TraceAnalysis) *float64 { value := item.DurationMillis; return &value })
	timeline.InputTokens = sumTraceInt(timeline.Analyses, func(item TraceAnalysis) *int64 { return item.InputTokens })
	timeline.OutputTokens = sumTraceInt(timeline.Analyses, func(item TraceAnalysis) *int64 { return item.OutputTokens })
	timeline.TotalTokens = sumTraceInt(timeline.Analyses, func(item TraceAnalysis) *int64 { return item.TotalTokens })
	timeline.CostUSD = sumTraceFloat(timeline.Analyses, func(item TraceAnalysis) *float64 { return item.CostUSD })
	return timeline, nil
}

func analyzeExecutionTrace(trace ExecutionTrace) TraceAnalysis {
	analysis := TraceAnalysis{
		TraceID: trace.TraceID, Status: trace.Status, DurationMillis: trace.DurationMillis,
		SpanCount: len(trace.Spans), ToolSequence: []string{}, OperationSequence: []string{},
	}
	services := map[string]struct{}{}
	modelSpans := make([]ExecutionSpan, 0)
	for _, span := range trace.Spans {
		if span.Service != "" && span.Service != "unknown" {
			services[span.Service] = struct{}{}
		}
		if analysis.Owner == "" {
			analysis.Owner = firstTraceString(span.Owner, span.Attributes["domainry.owner"])
		}
		if analysis.OwnerExecutionID == "" {
			analysis.OwnerExecutionID = traceString(span.Attributes["domainry.execution_id"])
		}
		if analysis.ThreadID == "" {
			analysis.ThreadID = traceString(span.Attributes["domainry.thread_id"])
		}
		if operation := traceString(span.Attributes["domainry.operation.key"]); operation != "" && len(analysis.OperationSequence) < 200 {
			analysis.OperationSequence = append(analysis.OperationSequence, operation)
		}
		spanKind := traceString(span.Attributes["domainry.span.kind"])
		if spanKind == "model" || traceString(span.Attributes["gen_ai.request.model"]) != "" {
			modelSpans = append(modelSpans, span)
		}
		if spanKind == "tool" || traceString(span.Attributes["domainry.tool.name"]) != "" {
			analysis.ToolCallCount++
			if tool := traceString(span.Attributes["domainry.tool.name"]); tool != "" && len(analysis.ToolSequence) < 200 {
				analysis.ToolSequence = append(analysis.ToolSequence, tool)
			}
		}
	}
	analysis.ServiceCount = len(services)
	analysis.ModelCallCount = len(modelSpans)
	analysis.InputTokens = sumModelInt(modelSpans, "gen_ai.usage.input_tokens")
	analysis.OutputTokens = sumModelInt(modelSpans, "gen_ai.usage.output_tokens")
	analysis.TotalTokens = sumModelInt(modelSpans, "gen_ai.usage.total_tokens")
	analysis.CostUSD = sumModelFloat(modelSpans, "gen_ai.usage.cost_usd", "domainry.gen_ai.cost")
	analysis.FirstTokenMillisAvg = averageModelFloat(modelSpans, "domainry.gen_ai.first_token_ms")
	return analysis
}

func firstTraceString(value string, attribute any) string {
	if value = strings.TrimSpace(value); value != "" {
		return value
	}
	return traceString(attribute)
}

func traceString(value any) string {
	text, _ := value.(string)
	return strings.TrimSpace(text)
}

func traceInt(value any) (*int64, bool) {
	switch typed := value.(type) {
	case int64:
		return &typed, true
	case int:
		converted := int64(typed)
		return &converted, true
	case float64:
		if typed != float64(int64(typed)) {
			return nil, false
		}
		converted := int64(typed)
		return &converted, true
	default:
		return nil, false
	}
}

func traceFloat(value any) (*float64, bool) {
	switch typed := value.(type) {
	case float64:
		return &typed, true
	case int64:
		converted := float64(typed)
		return &converted, true
	case int:
		converted := float64(typed)
		return &converted, true
	default:
		return nil, false
	}
}

func sumModelInt(spans []ExecutionSpan, key string) *int64 {
	if len(spans) == 0 {
		return nil
	}
	var total int64
	for _, span := range spans {
		value, ok := traceInt(span.Attributes[key])
		if !ok {
			return nil
		}
		total += *value
	}
	return &total
}

func sumModelFloat(spans []ExecutionSpan, keys ...string) *float64 {
	if len(spans) == 0 {
		return nil
	}
	var total float64
	for _, span := range spans {
		var value *float64
		for _, key := range keys {
			if candidate, ok := traceFloat(span.Attributes[key]); ok {
				value = candidate
				break
			}
		}
		if value == nil {
			return nil
		}
		total += *value
	}
	return &total
}

func averageModelFloat(spans []ExecutionSpan, key string) *float64 {
	total := sumModelFloat(spans, key)
	if total == nil {
		return nil
	}
	value := *total / float64(len(spans))
	return &value
}

func intDelta(left, right *int64) *int64 {
	if left == nil || right == nil {
		return nil
	}
	value := *right - *left
	return &value
}

func floatDelta(left, right float64) *float64 {
	value := right - left
	return &value
}

func floatPointerDelta(left, right *float64) *float64 {
	if left == nil || right == nil {
		return nil
	}
	return floatDelta(*left, *right)
}

func sumTraceInt(items []TraceAnalysis, value func(TraceAnalysis) *int64) *int64 {
	if len(items) == 0 {
		return nil
	}
	var total int64
	for _, item := range items {
		current := value(item)
		if current == nil {
			return nil
		}
		total += *current
	}
	return &total
}

func sumTraceFloat(items []TraceAnalysis, value func(TraceAnalysis) *float64) *float64 {
	if len(items) == 0 {
		return nil
	}
	var total float64
	for _, item := range items {
		current := value(item)
		if current == nil {
			return nil
		}
		total += *current
	}
	return &total
}

func (service *QueryService) TraceLink(traceID string) (TraceLink, error) {
	return service.links.Trace(traceID, time.Time{}, time.Time{})
}

func (service *QueryService) TraceLogs(ctx context.Context, traceID string, start, end time.Time, limit int) ([]TraceLog, error) {
	logs, err := service.logs.TraceLogs(ctx, traceID, start, end, limit)
	if err != nil {
		return nil, errors.New("trace log evidence unavailable")
	}
	return logs, nil
}

func (service *QueryService) Pipeline(ctx context.Context) PipelineSnapshot {
	now := service.now().UTC()
	backend, backendErr := service.metrics.Instant(ctx, MetricMonitoringBackendHealth, now)
	targets, targetErr := service.metrics.Instant(ctx, MetricTargetHealth, now)
	_, traceErr := service.traces.Search(ctx, TraceSearch{Start: now.Add(-15 * time.Minute), End: now, Limit: 1})
	_, alertErr := service.alerts.Active(ctx)
	return PipelineSnapshot{GeneratedAt: now, Signals: buildPipeline(now, backend, targets, backendErr, targetErr, traceErr, alertErr)}
}

func (service *QueryService) Overview(ctx context.Context) Overview {
	now := service.now().UTC()
	capacity := service.Capacity(ctx)
	queues := service.Queues(ctx)
	alerts, alertErr := service.alerts.Active(ctx)
	if alertErr != nil {
		alerts = []AlertView{}
	}
	failed, traceErr := service.SearchTraces(ctx, TraceSearch{Start: now.Add(-time.Hour), End: now, Limit: 10, Status: TraceStatusError})
	if traceErr != nil {
		failed = TraceSearchResult{Traces: []TraceSummary{}}
	}
	backend, backendErr := service.metrics.Instant(ctx, MetricMonitoringBackendHealth, now)
	targets, targetErr := service.metrics.Instant(ctx, MetricTargetHealth, now)
	pipeline := buildPipeline(now, backend, targets, backendErr, targetErr, traceErr, alertErr)
	severity := SeverityNormal
	var primary *Diagnosis
	var primaryQueue *QueueEvidence
	for index := range capacity.Diagnoses {
		diagnosis := &capacity.Diagnoses[index]
		if primary == nil || severityRank(diagnosis.Severity) > severityRank(primary.Severity) {
			primary = diagnosis
		}
	}
	for index := range queues.Queues {
		queue := &queues.Queues[index]
		if primaryQueue == nil || severityRank(queueSeverity(*queue)) > severityRank(queueSeverity(*primaryQueue)) {
			primaryQueue = queue
		}
		if queueSeverity := queueSeverity(*queue); severityRank(queueSeverity) > severityRank(severity) {
			severity = queueSeverity
		}
	}
	for _, alert := range alerts {
		if alert.State != AlertStateFiring {
			continue
		}
		candidate := SeverityWarning
		if alert.Severity == "critical" {
			candidate = SeverityCritical
		}
		if severityRank(candidate) > severityRank(severity) {
			severity = candidate
		}
	}
	if primary != nil && severityRank(primary.Severity) > severityRank(severity) {
		severity = primary.Severity
	}
	conclusion, rootCause, impact := overviewCopy(severity, primary, primaryQueue, alerts, pipeline)
	return Overview{
		GeneratedAt: now, Severity: severity, Conclusion: conclusion, RootCause: rootCause, Impact: impact,
		Capacities: capacity.Diagnoses, Queues: queues.Queues, ActiveAlerts: alerts, FailedTraces: failed.Traces, Pipeline: pipeline,
	}
}

func buildPipeline(now time.Time, backend, targets InstantMetricResult, backendErr, targetErr, traceErr, alertErr error) []PipelineSignal {
	backendByJob := map[string]MetricSample{}
	for _, sample := range backend.Samples {
		backendByJob[sample.Labels["job"]] = sample
	}
	result := []PipelineSignal{
		pipelineFromSamples("targets", "业务目标采集", targets.Samples, targetErr, "Prometheus 正在抓取 Domainry targets"),
		pipelineBackend("metrics", "Metrics", backendByJob, []string{"prometheus"}, backendErr, "Prometheus 查询可用"),
		pipelineBackend("traces", "Trace", backendByJob, []string{"tempo", "otel-collector"}, traceErr, "Collector 到 Tempo 链路可用"),
		pipelineBackend("logs", "Logs", backendByJob, []string{"loki", "alloy"}, backendErr, "Alloy 到 Loki 链路可用"),
		pipelineBackend("alerts", "告警通知", backendByJob, []string{"alertmanager"}, alertErr, "Alertmanager 查询可用"),
	}
	for index := range result {
		if result[index].ObservedAt.IsZero() && result[index].Availability == SignalAvailable {
			result[index].ObservedAt = now
		}
	}
	return result
}

func pipelineFromSamples(key, label string, samples []MetricSample, queryErr error, healthyDetail string) PipelineSignal {
	if queryErr != nil {
		return PipelineSignal{Key: key, Label: label, Availability: SignalUnknown, Detail: "查询失败，当前链路状态未知"}
	}
	if len(samples) == 0 {
		return PipelineSignal{Key: key, Label: label, Availability: SignalUnknown, Detail: "没有采集样本，不能据此判断健康"}
	}
	latest := time.Time{}
	for _, sample := range samples {
		if sample.Value != 1 {
			return PipelineSignal{Key: key, Label: label, Availability: SignalUnknown, Detail: "至少一个目标不可达", ObservedAt: sample.ObservedAt}
		}
		if sample.ObservedAt.After(latest) {
			latest = sample.ObservedAt
		}
	}
	return PipelineSignal{Key: key, Label: label, Availability: SignalAvailable, Detail: healthyDetail, ObservedAt: latest}
}

func pipelineBackend(key, label string, samples map[string]MetricSample, jobs []string, queryErr error, healthyDetail string) PipelineSignal {
	if queryErr != nil {
		return PipelineSignal{Key: key, Label: label, Availability: SignalUnknown, Detail: "后端查询失败，当前状态未知"}
	}
	selected := make([]MetricSample, 0, len(jobs))
	for _, job := range jobs {
		if sample, found := samples[job]; found {
			selected = append(selected, sample)
		}
	}
	return pipelineFromSamples(key, label, selected, nil, healthyDetail)
}

func overviewCopy(severity Severity, primary *Diagnosis, primaryQueue *QueueEvidence, alerts []AlertView, pipeline []PipelineSignal) (string, string, string) {
	unknownPipeline := 0
	for _, signal := range pipeline {
		if signal.Availability != SignalAvailable {
			unknownPipeline++
		}
	}
	if severity == SeverityCritical {
		if primary != nil && primary.Severity == SeverityCritical {
			return primary.Conclusion, primary.RootCause, primary.Impact
		}
		if primaryQueue != nil && queueSeverity(*primaryQueue) == SeverityCritical {
			return fmt.Sprintf("队列 %s / %s 无法收敛", primaryQueue.Owner, primaryQueue.Key), "Owner 判定完成速率不足以消化当前积压", "积压和等待时间会继续上升，新任务可能被拒绝"
		}
		return "存在严重告警，需要立即处理", "至少一条 critical 告警正在 firing", "业务请求、任务或监控通知可能已经受到影响"
	}
	if severity == SeverityWarning {
		if primary != nil && primary.Severity == SeverityWarning {
			return primary.Conclusion, primary.RootCause, primary.Impact
		}
		if primaryQueue != nil && queueSeverity(*primaryQueue) == SeverityWarning {
			return fmt.Sprintf("队列 %s / %s 正在持续增长", primaryQueue.Owner, primaryQueue.Key), "Owner 观测到到达速率高于完成速率", "如果增长持续，容量余量和等待时间会进一步恶化"
		}
		return "系统存在预警，需要确认增长趋势", fmt.Sprintf("当前有 %d 条活跃告警", len(alerts)), "尚未证明故障，但容量或依赖风险正在上升"
	}
	if severity == SeverityUnknown && primaryQueue != nil && queueSeverity(*primaryQueue) == SeverityUnknown {
		return fmt.Sprintf("队列 %s / %s 状态未知", primaryQueue.Owner, primaryQueue.Key), "Owner 没有提供可用的队列状态或采集失败", "当前无法判断积压是否正在收敛，禁止按健康处理"
	}
	if severity == SeverityUnknown || unknownPipeline > 0 {
		return "监控证据不完整，当前状态不能判定为健康", fmt.Sprintf("%d 条采集链路缺少可用证据", unknownPipeline), "排障结论的置信度下降，必须先恢复采集链路"
	}
	return "系统运行正常，当前容量仍有余量", "容量利用率低于预警阈值，采集链路完整", "暂未发现容量、告警或采集链路导致的业务影响"
}

func severityRank(severity Severity) int {
	switch severity {
	case SeverityCritical:
		return 4
	case SeverityWarning:
		return 3
	case SeverityUnknown:
		return 2
	case SeverityNormal:
		return 1
	default:
		return 0
	}
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
