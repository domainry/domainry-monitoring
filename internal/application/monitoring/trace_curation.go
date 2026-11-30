package monitoring

import (
	"context"
	"errors"
	"regexp"
	"sort"
	"strings"
	"time"

	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
)

var traceReferenceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type TraceReference struct {
	TraceID          string      `json:"trace_id"`
	Owner            string      `json:"owner,omitempty"`
	OwnerExecutionID string      `json:"owner_execution_id,omitempty"`
	ThreadID         string      `json:"thread_id,omitempty"`
	Status           TraceStatus `json:"status"`
	StartedAt        time.Time   `json:"started_at"`
}

type TraceFeedback struct {
	ID        string         `json:"id"`
	Trace     TraceReference `json:"trace"`
	Rating    string         `json:"rating"`
	Note      string         `json:"note,omitempty"`
	CreatedBy string         `json:"created_by"`
	CreatedAt time.Time      `json:"created_at"`
}

type EvaluationCase struct {
	ID        string         `json:"id"`
	Trace     TraceReference `json:"trace"`
	Status    string         `json:"status"`
	Reason    string         `json:"reason"`
	CreatedBy string         `json:"created_by"`
	CreatedAt time.Time      `json:"created_at"`
}

type QualityTrendPoint struct {
	Date     string  `json:"date"`
	Positive int     `json:"positive"`
	Negative int     `json:"negative"`
	Total    int     `json:"total"`
	Score    float64 `json:"score"`
}

type TraceCurationSnapshot struct {
	GeneratedAt       time.Time           `json:"generated_at"`
	ManagementEnabled bool                `json:"management_enabled"`
	Feedback          []TraceFeedback     `json:"feedback"`
	EvaluationCases   []EvaluationCase    `json:"evaluation_cases"`
	QualityTrend      []QualityTrendPoint `json:"quality_trend"`
}

type TraceFeedbackCommand struct {
	TraceID        string
	Rating         string
	Note           string
	Principal      OperatorPrincipal
	IdempotencyKey string
}

type EvaluationCaseCommand struct {
	TraceID        string
	Reason         string
	Principal      OperatorPrincipal
	IdempotencyKey string
}

type TraceCurationRepository interface {
	AddTraceFeedback(context.Context, TraceFeedbackCommand, TraceFeedback, string) (TraceFeedback, error)
	AddEvaluationCase(context.Context, EvaluationCaseCommand, EvaluationCase, string) (EvaluationCase, error)
	TraceCurationSnapshot(context.Context, OperatorPrincipal, int) ([]TraceFeedback, []EvaluationCase, error)
}

type TraceCurationService struct {
	repository TraceCurationRepository
	traces     TraceReader
	now        func() time.Time
}

func NewTraceCurationService(repository TraceCurationRepository, traces TraceReader, now func() time.Time) (*TraceCurationService, error) {
	if repository == nil || traces == nil {
		return nil, errors.New("Monitoring trace curation dependencies are incomplete")
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &TraceCurationService{repository: repository, traces: traces, now: now}, nil
}

func (service *TraceCurationService) AddFeedback(ctx context.Context, command TraceFeedbackCommand) (TraceFeedback, error) {
	command.TraceID = strings.ToLower(strings.TrimSpace(command.TraceID))
	command.Rating = strings.ToLower(strings.TrimSpace(command.Rating))
	command.Note = strings.TrimSpace(command.Note)
	if err := validateTraceCurationCommand(command.TraceID, command.Principal, command.IdempotencyKey); err != nil ||
		(command.Rating != "positive" && command.Rating != "negative") || !boundedOptionalOperatorText(command.Note, 2048) {
		return TraceFeedback{}, operatorError(OperatorStateInvalid, err)
	}
	reference, err := service.authoritativeTraceReference(ctx, command.TraceID)
	if err != nil {
		return TraceFeedback{}, err
	}
	now := service.now().UTC()
	id, err := newOperatorID("feedback")
	if err != nil {
		return TraceFeedback{}, operatorError(OperatorStateUnavailable, err)
	}
	record := TraceFeedback{ID: id, Trace: reference, Rating: command.Rating, Note: command.Note, CreatedBy: command.Principal.SubjectID, CreatedAt: now}
	record, err = service.repository.AddTraceFeedback(ctx, command, record, command.IdempotencyKey)
	return record, classifyOperatorRepositoryError(err)
}

func (service *TraceCurationService) CreateEvaluationCase(ctx context.Context, command EvaluationCaseCommand) (EvaluationCase, error) {
	command.TraceID = strings.ToLower(strings.TrimSpace(command.TraceID))
	command.Reason = strings.TrimSpace(command.Reason)
	if err := validateTraceCurationCommand(command.TraceID, command.Principal, command.IdempotencyKey); err != nil || !boundedOperatorText(command.Reason, 2048) {
		return EvaluationCase{}, operatorError(OperatorStateInvalid, err)
	}
	reference, err := service.authoritativeTraceReference(ctx, command.TraceID)
	if err != nil {
		return EvaluationCase{}, err
	}
	if reference.Status != TraceStatusError {
		return EvaluationCase{}, operatorError(OperatorStateConflict, errors.New("only failed traces can become evaluation cases"))
	}
	now := service.now().UTC()
	id, err := newOperatorID("evalcase")
	if err != nil {
		return EvaluationCase{}, operatorError(OperatorStateUnavailable, err)
	}
	record := EvaluationCase{ID: id, Trace: reference, Status: "open", Reason: command.Reason, CreatedBy: command.Principal.SubjectID, CreatedAt: now}
	record, err = service.repository.AddEvaluationCase(ctx, command, record, command.IdempotencyKey)
	return record, classifyOperatorRepositoryError(err)
}

func (service *TraceCurationService) Snapshot(ctx context.Context, principal OperatorPrincipal) (TraceCurationSnapshot, error) {
	if err := principal.validate(); err != nil {
		return TraceCurationSnapshot{}, operatorError(OperatorStateInvalid, err)
	}
	feedback, cases, err := service.repository.TraceCurationSnapshot(ctx, principal, 200)
	if err != nil {
		return TraceCurationSnapshot{}, operatorError(OperatorStateUnavailable, err)
	}
	return TraceCurationSnapshot{
		GeneratedAt: service.now().UTC(), ManagementEnabled: true, Feedback: feedback, EvaluationCases: cases,
		QualityTrend: buildQualityTrend(feedback),
	}, nil
}

func (service *TraceCurationService) authoritativeTraceReference(ctx context.Context, traceID string) (TraceReference, error) {
	trace, err := service.traces.Trace(ctx, traceID, time.Time{}, time.Time{})
	if err != nil {
		return TraceReference{}, operatorError(OperatorStateUnavailable, err)
	}
	analysis := analyzeExecutionTrace(trace)
	return TraceReference{TraceID: trace.TraceID, Owner: analysis.Owner, OwnerExecutionID: analysis.OwnerExecutionID, ThreadID: analysis.ThreadID, Status: trace.Status, StartedAt: trace.StartedAt.UTC()}, nil
}

func validateTraceCurationCommand(traceID string, principal OperatorPrincipal, idempotencyKey string) error {
	if !traceReferenceID.MatchString(traceID) {
		return errors.New("trace reference is invalid")
	}
	return errors.Join(principal.validate(), monitoringcontract.ValidateControlIdempotencyKey(idempotencyKey))
}

func buildQualityTrend(feedback []TraceFeedback) []QualityTrendPoint {
	byDate := map[string]*QualityTrendPoint{}
	for _, item := range feedback {
		date := item.CreatedAt.UTC().Format("2006-01-02")
		point := byDate[date]
		if point == nil {
			point = &QualityTrendPoint{Date: date}
			byDate[date] = point
		}
		if item.Rating == "positive" {
			point.Positive++
		} else if item.Rating == "negative" {
			point.Negative++
		}
		point.Total++
	}
	result := make([]QualityTrendPoint, 0, len(byDate))
	for _, point := range byDate {
		if point.Total > 0 {
			point.Score = float64(point.Positive) / float64(point.Total)
			result = append(result, *point)
		}
	}
	sort.Slice(result, func(left, right int) bool { return result[left].Date < result[right].Date })
	return result
}
