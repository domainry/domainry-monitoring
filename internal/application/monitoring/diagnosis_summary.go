package monitoring

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

var stableDiagnosisEvidenceIdentifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/-]*$`)

const (
	DiagnosisEvidenceContractVersion = "monitoring.diagnosis.evidence.v1"
	diagnosisSummaryClassification   = "inference"
	diagnosisSummaryDisclaimer       = "AI 摘要是基于确定性监控证据生成的推断，不是权威状态，也不能替代告警、容量结论、Runbook 或人工确认。"
	diagnosisSummaryCacheTTL         = 5 * time.Minute
	diagnosisSummaryFailureTTL       = 30 * time.Second
	maxSummaryEvidenceItems          = 64
)

// DiagnosisSummaryEvidence is the only model input. It deliberately contains
// no browser-supplied prompt, log line, trace identifier, business payload, or
// alert annotation. All fields are rebuilt from the typed deterministic
// evidence already owned by QueryService.
type DiagnosisSummaryEvidence struct {
	ContractVersion  string                      `json:"contract_version"`
	Severity         Severity                    `json:"severity"`
	CapacityCount    int                         `json:"capacity_count"`
	QueueCount       int                         `json:"queue_count"`
	ActiveAlertCount int                         `json:"active_alert_count"`
	FailedTraceCount int                         `json:"failed_trace_count"`
	Capacities       []DiagnosisCapacityEvidence `json:"capacities"`
	Queues           []DiagnosisQueueEvidence    `json:"queues"`
	Alerts           []DiagnosisAlertEvidence    `json:"alerts"`
	Pipeline         []DiagnosisPipelineEvidence `json:"pipeline"`
}

type DiagnosisCapacityEvidence struct {
	Code             string             `json:"code"`
	Severity         Severity           `json:"severity"`
	Owner            string             `json:"owner"`
	Service          string             `json:"service,omitempty"`
	Key              string             `json:"key"`
	ResourceKind     string             `json:"resource_kind"`
	Availability     SignalAvailability `json:"availability"`
	Current          *float64           `json:"current,omitempty"`
	Limit            *float64           `json:"limit,omitempty"`
	Headroom         *float64           `json:"headroom,omitempty"`
	UtilizationRatio *float64           `json:"utilization_ratio,omitempty"`
	GrowthRate       *float64           `json:"growth_rate,omitempty"`
	ExhaustionETA    *float64           `json:"exhaustion_eta_seconds,omitempty"`
}

type DiagnosisQueueEvidence struct {
	Owner            string             `json:"owner"`
	Service          string             `json:"service,omitempty"`
	Key              string             `json:"key"`
	Availability     SignalAvailability `json:"availability"`
	State            QueueState         `json:"state"`
	Depth            *float64           `json:"depth,omitempty"`
	OldestAgeSeconds *float64           `json:"oldest_age_seconds,omitempty"`
	ArrivalRate      *float64           `json:"arrival_rate,omitempty"`
	CompletionRate   *float64           `json:"completion_rate,omitempty"`
	DrainETASeconds  *float64           `json:"drain_eta_seconds,omitempty"`
}

type DiagnosisAlertEvidence struct {
	Name     string     `json:"name"`
	State    AlertState `json:"state"`
	Severity string     `json:"severity"`
	Owner    string     `json:"owner"`
	Service  string     `json:"service,omitempty"`
}

type DiagnosisPipelineEvidence struct {
	Key          string             `json:"key"`
	Availability SignalAvailability `json:"availability"`
}

type DiagnosisInference struct {
	Summary         string   `json:"summary"`
	SuggestedChecks []string `json:"suggested_checks"`
	Uncertainties   []string `json:"uncertainties"`
}

type DiagnosisSummary struct {
	Availability            SignalAvailability `json:"availability"`
	Classification          string             `json:"classification"`
	GeneratedAt             time.Time          `json:"generated_at"`
	Model                   string             `json:"model,omitempty"`
	EvidenceContractVersion string             `json:"evidence_contract_version"`
	EvidenceSHA256          string             `json:"evidence_sha256,omitempty"`
	Summary                 string             `json:"summary,omitempty"`
	SuggestedChecks         []string           `json:"suggested_checks"`
	Uncertainties           []string           `json:"uncertainties"`
	Disclaimer              string             `json:"disclaimer"`
	Cached                  bool               `json:"cached"`
}

type OverviewReader interface {
	Overview(context.Context) Overview
}

type DiagnosisInferenceProvider interface {
	Model() string
	Summarize(context.Context, DiagnosisSummaryEvidence) (DiagnosisInference, error)
}

type DiagnosisSummaryService struct {
	overviews OverviewReader
	provider  DiagnosisInferenceProvider
	now       func() time.Time

	mu       sync.Mutex
	cache    *diagnosisSummaryCache
	inFlight chan struct{}
}

type diagnosisSummaryCache struct {
	value     DiagnosisSummary
	expiresAt time.Time
}

func NewDiagnosisSummaryService(overviews OverviewReader, provider DiagnosisInferenceProvider, now func() time.Time) (*DiagnosisSummaryService, error) {
	if overviews == nil {
		return nil, errors.New("diagnosis summary overview source is required")
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &DiagnosisSummaryService{overviews: overviews, provider: provider, now: now}, nil
}

func (service *DiagnosisSummaryService) Configured() bool {
	return service != nil && service.provider != nil
}

func (service *DiagnosisSummaryService) Generate(ctx context.Context) DiagnosisSummary {
	now := service.now().UTC()
	base := DiagnosisSummary{
		Availability: SignalNotConfigured, Classification: diagnosisSummaryClassification, GeneratedAt: now,
		EvidenceContractVersion: DiagnosisEvidenceContractVersion, SuggestedChecks: []string{}, Uncertainties: []string{}, Disclaimer: diagnosisSummaryDisclaimer,
	}
	if service.provider == nil {
		return base
	}

	service.mu.Lock()
	if service.cache != nil && now.Before(service.cache.expiresAt) {
		cached := service.cache.value
		cached.Cached = true
		service.mu.Unlock()
		return cached
	}
	if service.inFlight != nil {
		done := service.inFlight
		service.mu.Unlock()
		select {
		case <-ctx.Done():
			base.Availability = SignalUnknown
			base.Model = boundedEvidenceIdentifier(service.provider.Model(), 128)
			return base
		case <-done:
			service.mu.Lock()
			defer service.mu.Unlock()
			if service.cache == nil {
				base.Availability = SignalUnknown
				return base
			}
			cached := service.cache.value
			cached.Cached = true
			return cached
		}
	}
	service.inFlight = make(chan struct{})
	done := service.inFlight
	service.mu.Unlock()

	evidence := buildDiagnosisSummaryEvidence(service.overviews.Overview(ctx))
	evidencePayload, marshalErr := json.Marshal(evidence)
	hash := ""
	if marshalErr == nil {
		digest := sha256.Sum256(evidencePayload)
		hash = hex.EncodeToString(digest[:])
	}
	result := base
	result.Model = boundedEvidenceIdentifier(service.provider.Model(), 128)
	result.EvidenceSHA256 = hash
	cacheTTL := diagnosisSummaryFailureTTL
	if marshalErr == nil {
		inference, err := service.provider.Summarize(ctx, evidence)
		if err == nil {
			if normalized, valid := normalizeDiagnosisInference(inference); valid {
				result.Availability = SignalAvailable
				result.Summary = normalized.Summary
				result.SuggestedChecks = normalized.SuggestedChecks
				result.Uncertainties = normalized.Uncertainties
				cacheTTL = diagnosisSummaryCacheTTL
			} else {
				result.Availability = SignalUnknown
			}
		} else {
			result.Availability = SignalUnknown
		}
	} else {
		result.Availability = SignalUnknown
	}

	service.mu.Lock()
	service.cache = &diagnosisSummaryCache{value: result, expiresAt: now.Add(cacheTTL)}
	service.inFlight = nil
	close(done)
	service.mu.Unlock()
	return result
}

func buildDiagnosisSummaryEvidence(overview Overview) DiagnosisSummaryEvidence {
	result := DiagnosisSummaryEvidence{
		ContractVersion: DiagnosisEvidenceContractVersion,
		Severity:        overview.Severity,
		CapacityCount:   len(overview.Capacities), QueueCount: len(overview.Queues), ActiveAlertCount: len(overview.ActiveAlerts), FailedTraceCount: len(overview.FailedTraces),
		Capacities: []DiagnosisCapacityEvidence{}, Queues: []DiagnosisQueueEvidence{}, Alerts: []DiagnosisAlertEvidence{}, Pipeline: []DiagnosisPipelineEvidence{},
	}
	for _, item := range overview.Capacities[:min(len(overview.Capacities), maxSummaryEvidenceItems)] {
		result.Capacities = append(result.Capacities, DiagnosisCapacityEvidence{
			Code: boundedEvidenceIdentifier(item.Code, 128), Severity: item.Severity, Owner: boundedEvidenceIdentifier(item.Evidence.Owner, 128), Service: boundedEvidenceIdentifier(item.Evidence.Service, 128),
			Key: boundedEvidenceIdentifier(item.Evidence.Key, 128), ResourceKind: boundedEvidenceIdentifier(item.Evidence.ResourceKind, 128), Availability: item.Evidence.Availability,
			Current: item.Evidence.Current, Limit: item.Evidence.Limit, Headroom: item.Evidence.Headroom, UtilizationRatio: item.Evidence.UtilizationRatio,
			GrowthRate: item.Evidence.GrowthRate, ExhaustionETA: item.Evidence.ExhaustionETASeconds,
		})
	}
	for _, item := range overview.Queues[:min(len(overview.Queues), maxSummaryEvidenceItems)] {
		result.Queues = append(result.Queues, DiagnosisQueueEvidence{
			Owner: boundedEvidenceIdentifier(item.Owner, 128), Service: boundedEvidenceIdentifier(item.Service, 128), Key: boundedEvidenceIdentifier(item.Key, 128),
			Availability: item.Availability, State: item.State, Depth: item.Depth, OldestAgeSeconds: item.OldestAgeSeconds,
			ArrivalRate: item.ArrivalRate, CompletionRate: item.CompletionRate, DrainETASeconds: item.DrainETASeconds,
		})
	}
	for _, item := range overview.ActiveAlerts[:min(len(overview.ActiveAlerts), maxSummaryEvidenceItems)] {
		result.Alerts = append(result.Alerts, DiagnosisAlertEvidence{
			Name: boundedEvidenceIdentifier(item.Name, 128), State: item.State, Severity: boundedEvidenceIdentifier(item.Severity, 32),
			Owner: boundedEvidenceIdentifier(item.Owner, 128), Service: boundedEvidenceIdentifier(item.Service, 128),
		})
	}
	for _, item := range overview.Pipeline[:min(len(overview.Pipeline), maxSummaryEvidenceItems)] {
		result.Pipeline = append(result.Pipeline, DiagnosisPipelineEvidence{Key: boundedEvidenceIdentifier(item.Key, 128), Availability: item.Availability})
	}
	sort.Slice(result.Capacities, func(i, j int) bool {
		left, right := result.Capacities[i], result.Capacities[j]
		return left.Owner+"\x00"+left.Service+"\x00"+left.Key < right.Owner+"\x00"+right.Service+"\x00"+right.Key
	})
	sort.Slice(result.Queues, func(i, j int) bool {
		left, right := result.Queues[i], result.Queues[j]
		return left.Owner+"\x00"+left.Service+"\x00"+left.Key < right.Owner+"\x00"+right.Service+"\x00"+right.Key
	})
	sort.Slice(result.Alerts, func(i, j int) bool {
		left, right := result.Alerts[i], result.Alerts[j]
		return left.Owner+"\x00"+left.Service+"\x00"+left.Name < right.Owner+"\x00"+right.Service+"\x00"+right.Name
	})
	sort.Slice(result.Pipeline, func(i, j int) bool { return result.Pipeline[i].Key < result.Pipeline[j].Key })
	return result
}

func normalizeDiagnosisInference(input DiagnosisInference) (DiagnosisInference, bool) {
	summary, ok := inferenceText(input.Summary, 2000)
	if !ok {
		return DiagnosisInference{}, false
	}
	checks, ok := inferenceTextList(input.SuggestedChecks, 5, 512)
	if !ok {
		return DiagnosisInference{}, false
	}
	uncertainties, ok := inferenceTextList(input.Uncertainties, 5, 512)
	if !ok {
		return DiagnosisInference{}, false
	}
	return DiagnosisInference{Summary: summary, SuggestedChecks: checks, Uncertainties: uncertainties}, true
}

func inferenceTextList(values []string, maximum, maximumBytes int) ([]string, bool) {
	if len(values) > maximum {
		return nil, false
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		normalized, ok := inferenceText(value, maximumBytes)
		if !ok {
			return nil, false
		}
		result = append(result, normalized)
	}
	return result, true
}

func inferenceText(value string, maximumBytes int) (string, bool) {
	value = strings.TrimSpace(value)
	return value, value != "" && len(value) <= maximumBytes && utf8.ValidString(value)
}

func boundedEvidenceIdentifier(value string, maximumBytes int) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maximumBytes || !stableDiagnosisEvidenceIdentifier.MatchString(value) {
		return ""
	}
	return value
}
