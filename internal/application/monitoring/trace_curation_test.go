package monitoring

import (
	"context"
	"testing"
	"time"
)

type traceCurationRepositoryStub struct {
	feedback []TraceFeedback
	cases    []EvaluationCase
}

func (repository *traceCurationRepositoryStub) AddTraceFeedback(_ context.Context, _ TraceFeedbackCommand, record TraceFeedback, _ string) (TraceFeedback, error) {
	repository.feedback = append(repository.feedback, record)
	return record, nil
}

func (repository *traceCurationRepositoryStub) AddEvaluationCase(_ context.Context, _ EvaluationCaseCommand, record EvaluationCase, _ string) (EvaluationCase, error) {
	repository.cases = append(repository.cases, record)
	return record, nil
}

func (repository *traceCurationRepositoryStub) TraceCurationSnapshot(context.Context, OperatorPrincipal, int) ([]TraceFeedback, []EvaluationCase, error) {
	return repository.feedback, repository.cases, nil
}

func TestTraceCurationUsesAuthoritativeTraceMetadataAndDoesNotZeroFillQualityDays(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	traceID := "0123456789abcdef0123456789abcdef"
	trace := ExecutionTrace{TraceID: traceID, StartedAt: now.Add(-time.Hour), Status: TraceStatusError, Spans: []ExecutionSpan{{
		SpanID: "0123456789abcdef", Owner: "agent", Service: "domainry-agent", StartedAt: now.Add(-time.Hour), Attributes: map[string]any{
			"domainry.owner": "agent", "domainry.execution_id": "execution-42", "domainry.thread_id": "agentthread_0123456789abcdef",
		},
	}}}
	repository := &traceCurationRepositoryStub{}
	service, err := NewTraceCurationService(repository, traceReaderStub{traces: map[string]ExecutionTrace{traceID: trace}}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	principal := OperatorPrincipal{WorkspaceID: "workspace-a", SubjectID: "operator-a"}
	feedback, err := service.AddFeedback(t.Context(), TraceFeedbackCommand{TraceID: traceID, Rating: "positive", Note: "good", Principal: principal, IdempotencyKey: "feedback-1"})
	if err != nil {
		t.Fatal(err)
	}
	if feedback.Trace.Owner != "agent" || feedback.Trace.OwnerExecutionID != "execution-42" || feedback.Trace.ThreadID != "agentthread_0123456789abcdef" || feedback.Trace.Status != TraceStatusError {
		t.Fatalf("feedback=%#v", feedback)
	}
	caseRecord, err := service.CreateEvaluationCase(t.Context(), EvaluationCaseCommand{TraceID: traceID, Reason: "regression", Principal: principal, IdempotencyKey: "case-1"})
	if err != nil || caseRecord.Status != "open" {
		t.Fatalf("case=%#v err=%v", caseRecord, err)
	}
	snapshot, err := service.Snapshot(t.Context(), principal)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.QualityTrend) != 1 || snapshot.QualityTrend[0].Date != "2026-11-30" || snapshot.QualityTrend[0].Score != 1 || len(snapshot.EvaluationCases) != 1 {
		t.Fatalf("snapshot=%#v", snapshot)
	}
}

func TestEvaluationCaseRejectsSuccessfulTrace(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	traceID := "0123456789abcdef0123456789abcdef"
	service, err := NewTraceCurationService(&traceCurationRepositoryStub{}, traceReaderStub{traces: map[string]ExecutionTrace{traceID: {TraceID: traceID, StartedAt: now, Status: TraceStatusOK, Spans: []ExecutionSpan{{SpanID: "0123456789abcdef", StartedAt: now, Attributes: map[string]any{}}}}}}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.CreateEvaluationCase(t.Context(), EvaluationCaseCommand{TraceID: traceID, Reason: "should fail", Principal: OperatorPrincipal{WorkspaceID: "workspace-a", SubjectID: "operator-a"}, IdempotencyKey: "case-1"})
	if OperatorStateErrorCodeOf(err) != OperatorStateConflict {
		t.Fatalf("err=%v", err)
	}
}
