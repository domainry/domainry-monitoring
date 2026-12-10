package operatorstate

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
	monitoringsqlite "github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/sqlite"
	_ "modernc.org/sqlite"
)

func testStore(t *testing.T) (*Store, *sql.DB) {
	t.Helper()
	database, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "monitor.db")+"?_pragma=foreign_keys(ON)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	store, err := New(database, monitoringsqlite.NewEngine().Renderer(""))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	return store, database
}

func TestIncidentMutationsAreTenantScopedAndStrictlyIdempotent(t *testing.T) {
	store, _ := testStore(t)
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	identity := monitoring.IncidentIdentity{Fingerprint: "0123456789abcdef", AlertName: "DomainryQueueStalled", Owner: "report", Service: "domainry-runtime", StartedAt: now.Add(-time.Hour)}
	principal := monitoring.OperatorPrincipal{TenantID: "tenant-a", SubjectID: "operator-a"}
	ack := monitoring.IncidentAcknowledgeCommand{Identity: identity, Note: "Investigating", Principal: principal, IdempotencyKey: "acknowledge-incident-1"}
	first, err := store.Acknowledge(t.Context(), ack, now)
	if err != nil || !first.Acknowledged || first.AcknowledgedBy != "operator-a" {
		t.Fatalf("first=%#v err=%v", first, err)
	}
	replay, err := store.Acknowledge(t.Context(), ack, now.Add(time.Minute))
	if err != nil || !replay.AcknowledgedAt.Equal(first.AcknowledgedAt) {
		t.Fatalf("replay=%#v err=%v", replay, err)
	}
	changed := ack
	changed.Note = "Different request"
	if _, err = store.Acknowledge(t.Context(), changed, now); !errors.Is(err, monitoring.ErrOperatorStateConflict) {
		t.Fatalf("changed acknowledgement err=%v", err)
	}
	note := monitoring.IncidentNoteCommand{Identity: identity, Body: "Queue drain started", Principal: principal, IdempotencyKey: "incident-note-1"}
	recorded, err := store.AddNote(t.Context(), note, "note_0123456789abcdef0123456789abcdef", now.Add(time.Minute))
	if err != nil || len(recorded.Notes) != 1 {
		t.Fatalf("recorded=%#v err=%v", recorded, err)
	}
	replayed, err := store.AddNote(t.Context(), note, "note_ffffffffffffffffffffffffffffffff", now.Add(2*time.Minute))
	if err != nil || len(replayed.Notes) != 1 || replayed.Notes[0].ID != recorded.Notes[0].ID {
		t.Fatalf("replayed=%#v err=%v", replayed, err)
	}
	other, found, err := store.Incident(t.Context(), monitoring.OperatorPrincipal{TenantID: "tenant-b", SubjectID: "operator-a"}, identity.ID())
	if err != nil || found || other.ID != "" {
		t.Fatalf("cross tenant record=%#v found=%v err=%v", other, found, err)
	}
}

func TestMaintenanceReservationSurvivesRetryAndCancellationIsExact(t *testing.T) {
	store, _ := testStore(t)
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	principal := monitoring.OperatorPrincipal{TenantID: "tenant-a", SubjectID: "operator-a"}
	command := monitoring.MaintenanceCreateCommand{
		Scope:    monitoring.MaintenanceScope{Owner: "report", Service: "domainry-runtime", AlertName: "DomainryQueueStalled"},
		StartsAt: now, EndsAt: now.Add(2 * time.Hour), Reason: "Drain queue", Reference: "INC-42", Principal: principal, IdempotencyKey: "maintenance-create-1",
	}
	window, err := store.ReserveMaintenance(t.Context(), command, "maintenance_0123456789abcdef0123456789abcdef", now)
	if err != nil || window.SilenceID != "" {
		t.Fatalf("reserve=%#v err=%v", window, err)
	}
	replay, err := store.ReserveMaintenance(t.Context(), command, "maintenance_ffffffffffffffffffffffffffffffff", now.Add(time.Minute))
	if err != nil || replay.ID != window.ID {
		t.Fatalf("replay=%#v err=%v", replay, err)
	}
	active, err := store.ActivateMaintenance(t.Context(), principal, window.ID, "silence-1")
	if err != nil || active.SilenceID != "silence-1" {
		t.Fatalf("active=%#v err=%v", active, err)
	}
	cancel := monitoring.MaintenanceCancelCommand{ID: window.ID, Principal: principal, IdempotencyKey: "maintenance-cancel-1"}
	cancelled, err := store.CancelMaintenance(t.Context(), cancel, now.Add(time.Hour))
	if err != nil || cancelled.CancelledAt.IsZero() {
		t.Fatalf("cancelled=%#v err=%v", cancelled, err)
	}
	replayedCancel, err := store.CancelMaintenance(t.Context(), cancel, now.Add(90*time.Minute))
	if err != nil || !replayedCancel.CancelledAt.Equal(cancelled.CancelledAt) {
		t.Fatalf("replayed cancel=%#v err=%v", replayedCancel, err)
	}
	cancel.IdempotencyKey = "maintenance-cancel-2"
	if _, err = store.CancelMaintenance(t.Context(), cancel, now); !errors.Is(err, monitoring.ErrOperatorStateConflict) {
		t.Fatalf("changed cancel err=%v", err)
	}
}

func TestSchemaContainsOnlyMonitorOperatorStateTables(t *testing.T) {
	_, database := testStore(t)
	rows, err := database.QueryContext(context.Background(), `SELECT name FROM sqlite_master WHERE type='table' AND name LIKE '_monitor_%' ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var names []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	want := []string{"_monitor_evaluation_cases", "_monitor_incident_notes", "_monitor_incidents", "_monitor_maintenance_windows", "_monitor_trace_feedback"}
	if len(names) != len(want) {
		t.Fatalf("tables=%v", names)
	}
	for index := range want {
		if names[index] != want[index] {
			t.Fatalf("tables=%v", names)
		}
	}
}

func TestTraceCurationIsTenantScopedAndStrictlyIdempotent(t *testing.T) {
	store, _ := testStore(t)
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	principal := monitoring.OperatorPrincipal{TenantID: "tenant-a", SubjectID: "operator-a"}
	reference := monitoring.TraceReference{TraceID: "0123456789abcdef0123456789abcdef", Owner: "agent", OwnerExecutionID: "execution-42", ThreadID: "agentthread_42", Status: monitoring.TraceStatusError, StartedAt: now.Add(-time.Minute)}
	feedbackCommand := monitoring.TraceFeedbackCommand{TraceID: reference.TraceID, Rating: "negative", Note: "bad", Principal: principal, IdempotencyKey: "feedback-1"}
	feedback := monitoring.TraceFeedback{ID: "feedback_0123456789abcdef0123456789abcdef", Trace: reference, Rating: "negative", Note: "bad", CreatedBy: principal.SubjectID, CreatedAt: now}
	first, err := store.AddTraceFeedback(t.Context(), feedbackCommand, feedback, feedbackCommand.IdempotencyKey)
	if err != nil || first.ID != feedback.ID {
		t.Fatalf("first=%#v err=%v", first, err)
	}
	replay, err := store.AddTraceFeedback(t.Context(), feedbackCommand, monitoring.TraceFeedback{ID: "feedback_ffffffffffffffffffffffffffffffff", Trace: reference, Rating: "negative", Note: "bad", CreatedBy: principal.SubjectID, CreatedAt: now.Add(time.Minute)}, feedbackCommand.IdempotencyKey)
	if err != nil || replay.ID != feedback.ID {
		t.Fatalf("replay=%#v err=%v", replay, err)
	}
	changed := feedback
	changed.Rating = "positive"
	if _, err = store.AddTraceFeedback(t.Context(), feedbackCommand, changed, feedbackCommand.IdempotencyKey); !errors.Is(err, monitoring.ErrOperatorStateConflict) {
		t.Fatalf("changed feedback err=%v", err)
	}
	caseCommand := monitoring.EvaluationCaseCommand{TraceID: reference.TraceID, Reason: "regression", Principal: principal, IdempotencyKey: "case-1"}
	caseRecord := monitoring.EvaluationCase{ID: "evalcase_0123456789abcdef0123456789abcdef", Trace: reference, Status: "open", Reason: "regression", CreatedBy: principal.SubjectID, CreatedAt: now}
	if _, err = store.AddEvaluationCase(t.Context(), caseCommand, caseRecord, caseCommand.IdempotencyKey); err != nil {
		t.Fatal(err)
	}
	feedbackItems, caseItems, err := store.TraceCurationSnapshot(t.Context(), principal, 20)
	if err != nil || len(feedbackItems) != 1 || len(caseItems) != 1 {
		t.Fatalf("feedback=%#v cases=%#v err=%v", feedbackItems, caseItems, err)
	}
	otherFeedback, otherCases, err := store.TraceCurationSnapshot(t.Context(), monitoring.OperatorPrincipal{TenantID: "tenant-b", SubjectID: "operator-a"}, 20)
	if err != nil || len(otherFeedback) != 0 || len(otherCases) != 0 {
		t.Fatalf("cross tenant feedback=%#v cases=%#v err=%v", otherFeedback, otherCases, err)
	}
}

type serviceAlertReader struct{ alert monitoring.AlertView }

func (reader serviceAlertReader) Active(context.Context) ([]monitoring.AlertView, error) {
	if reader.alert.Fingerprint == "" {
		return []monitoring.AlertView{}, nil
	}
	return []monitoring.AlertView{reader.alert}, nil
}

type retrySilencer struct{ calls int }

func (silencer *retrySilencer) Ensure(context.Context, monitoring.MaintenanceWindow) (string, error) {
	silencer.calls++
	if silencer.calls == 1 {
		return "", errors.New("Alertmanager unavailable")
	}
	return "silence-1", nil
}

func (*retrySilencer) Delete(context.Context, string) error { return nil }

func TestOperatorServiceRetainsProvisioningReservationForSafeRetry(t *testing.T) {
	store, _ := testStore(t)
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	silencer := &retrySilencer{}
	service, err := monitoring.NewOperatorService(store, serviceAlertReader{}, silencer, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	command := monitoring.MaintenanceCreateCommand{
		Scope: monitoring.MaintenanceScope{Owner: "report"}, StartsAt: now, EndsAt: now.Add(time.Hour), Reason: "Deploy report worker",
		Principal: monitoring.OperatorPrincipal{TenantID: "tenant-a", SubjectID: "operator-a"}, IdempotencyKey: "maintenance-safe-retry-1",
	}
	if _, err = service.CreateMaintenance(t.Context(), command); monitoring.OperatorStateErrorCodeOf(err) != monitoring.OperatorStateUnavailable {
		t.Fatalf("first err=%v", err)
	}
	incidents, windows, err := store.Snapshot(t.Context(), command.Principal, 10)
	if err != nil || len(incidents) != 0 || len(windows) != 1 || windows[0].SilenceID != "" {
		t.Fatalf("incidents=%v windows=%#v err=%v", incidents, windows, err)
	}
	retried, err := service.CreateMaintenance(t.Context(), command)
	if err != nil || retried.SilenceID != "silence-1" || silencer.calls != 2 || retried.ID != windows[0].ID {
		t.Fatalf("retried=%#v calls=%d err=%v", retried, silencer.calls, err)
	}
}

func TestOperatorServiceRequiresExactActiveAlertBeforeNewIncident(t *testing.T) {
	store, _ := testStore(t)
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	alert := monitoring.AlertView{Fingerprint: "0123456789abcdef", Name: "DomainryQueueStalled", Owner: "report", Service: "domainry-runtime", State: monitoring.AlertStateFiring, StartedAt: now.Add(-time.Hour)}
	service, err := monitoring.NewOperatorService(store, serviceAlertReader{alert: alert}, &retrySilencer{calls: 1}, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	identity := monitoring.IncidentIdentity{Fingerprint: alert.Fingerprint, AlertName: alert.Name, Owner: alert.Owner, Service: "different-service", StartedAt: alert.StartedAt}
	_, err = service.AddNote(t.Context(), monitoring.IncidentNoteCommand{Identity: identity, Body: "Investigating", Principal: monitoring.OperatorPrincipal{TenantID: "tenant-a", SubjectID: "operator-a"}, IdempotencyKey: "incident-note-exact-alert-1"})
	if monitoring.OperatorStateErrorCodeOf(err) != monitoring.OperatorStateAlertNotActive {
		t.Fatalf("err=%v", err)
	}
}
