package operatorstate

import (
	"context"
	"database/sql"
	"errors"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

func (store *Store) AddTraceFeedback(ctx context.Context, command monitoring.TraceFeedbackCommand, record monitoring.TraceFeedback, key string) (monitoring.TraceFeedback, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return monitoring.TraceFeedback{}, err
	}
	defer tx.Rollback()
	if existing, found, loadErr := loadTraceFeedbackByKey(ctx, tx, command.Principal.WorkspaceID, key); loadErr != nil {
		return monitoring.TraceFeedback{}, loadErr
	} else if found {
		if existing.Trace.TraceID != record.Trace.TraceID || existing.Rating != record.Rating || existing.Note != record.Note || existing.CreatedBy != record.CreatedBy {
			return monitoring.TraceFeedback{}, monitoring.ErrOperatorStateConflict
		}
		return existing, tx.Commit()
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO _monitor_trace_feedback
      (workspace_id,id,trace_id,owner,owner_execution_id,thread_id,trace_status,trace_started_at_ns,rating,note,created_by,created_at_ns,idempotency_key)
      VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, command.Principal.WorkspaceID, record.ID, record.Trace.TraceID, record.Trace.Owner, record.Trace.OwnerExecutionID,
		record.Trace.ThreadID, record.Trace.Status, record.Trace.StartedAt.UnixNano(), record.Rating, record.Note, record.CreatedBy, record.CreatedAt.UnixNano(), key)
	if err != nil {
		return monitoring.TraceFeedback{}, classifyConstraint(err)
	}
	if err = tx.Commit(); err != nil {
		return monitoring.TraceFeedback{}, err
	}
	return record, nil
}

func (store *Store) AddEvaluationCase(ctx context.Context, command monitoring.EvaluationCaseCommand, record monitoring.EvaluationCase, key string) (monitoring.EvaluationCase, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return monitoring.EvaluationCase{}, err
	}
	defer tx.Rollback()
	if existing, found, loadErr := loadEvaluationCaseByKey(ctx, tx, command.Principal.WorkspaceID, key); loadErr != nil {
		return monitoring.EvaluationCase{}, loadErr
	} else if found {
		if existing.Trace.TraceID != record.Trace.TraceID || existing.Reason != record.Reason || existing.CreatedBy != record.CreatedBy {
			return monitoring.EvaluationCase{}, monitoring.ErrOperatorStateConflict
		}
		return existing, tx.Commit()
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO _monitor_evaluation_cases
      (workspace_id,id,trace_id,owner,owner_execution_id,thread_id,trace_status,trace_started_at_ns,status,reason,created_by,created_at_ns,idempotency_key)
      VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, command.Principal.WorkspaceID, record.ID, record.Trace.TraceID, record.Trace.Owner, record.Trace.OwnerExecutionID,
		record.Trace.ThreadID, record.Trace.Status, record.Trace.StartedAt.UnixNano(), record.Status, record.Reason, record.CreatedBy, record.CreatedAt.UnixNano(), key)
	if err != nil {
		return monitoring.EvaluationCase{}, classifyConstraint(err)
	}
	if err = tx.Commit(); err != nil {
		return monitoring.EvaluationCase{}, err
	}
	return record, nil
}

func (store *Store) TraceCurationSnapshot(ctx context.Context, principal monitoring.OperatorPrincipal, limit int) ([]monitoring.TraceFeedback, []monitoring.EvaluationCase, error) {
	feedbackRows, err := store.db.QueryContext(ctx, `SELECT id,trace_id,owner,owner_execution_id,thread_id,trace_status,trace_started_at_ns,rating,note,created_by,created_at_ns FROM _monitor_trace_feedback WHERE workspace_id=? ORDER BY created_at_ns DESC,id DESC LIMIT ?`, principal.WorkspaceID, limit)
	if err != nil {
		return nil, nil, err
	}
	feedback := make([]monitoring.TraceFeedback, 0)
	for feedbackRows.Next() {
		item, scanErr := scanTraceFeedback(feedbackRows)
		if scanErr != nil {
			feedbackRows.Close()
			return nil, nil, scanErr
		}
		feedback = append(feedback, item)
	}
	if err = feedbackRows.Err(); err != nil {
		feedbackRows.Close()
		return nil, nil, err
	}
	feedbackRows.Close()
	caseRows, err := store.db.QueryContext(ctx, `SELECT id,trace_id,owner,owner_execution_id,thread_id,trace_status,trace_started_at_ns,status,reason,created_by,created_at_ns FROM _monitor_evaluation_cases WHERE workspace_id=? ORDER BY created_at_ns DESC,id DESC LIMIT ?`, principal.WorkspaceID, limit)
	if err != nil {
		return nil, nil, err
	}
	defer caseRows.Close()
	cases := make([]monitoring.EvaluationCase, 0)
	for caseRows.Next() {
		item, scanErr := scanEvaluationCase(caseRows)
		if scanErr != nil {
			return nil, nil, scanErr
		}
		cases = append(cases, item)
	}
	return feedback, cases, caseRows.Err()
}

func loadTraceFeedbackByKey(ctx context.Context, db queryer, workspaceID, key string) (monitoring.TraceFeedback, bool, error) {
	row := db.QueryRowContext(ctx, `SELECT id,trace_id,owner,owner_execution_id,thread_id,trace_status,trace_started_at_ns,rating,note,created_by,created_at_ns FROM _monitor_trace_feedback WHERE workspace_id=? AND idempotency_key=?`, workspaceID, key)
	item, err := scanTraceFeedback(row)
	if errors.Is(err, sql.ErrNoRows) {
		return monitoring.TraceFeedback{}, false, nil
	}
	return item, err == nil, err
}

func loadEvaluationCaseByKey(ctx context.Context, db queryer, workspaceID, key string) (monitoring.EvaluationCase, bool, error) {
	row := db.QueryRowContext(ctx, `SELECT id,trace_id,owner,owner_execution_id,thread_id,trace_status,trace_started_at_ns,status,reason,created_by,created_at_ns FROM _monitor_evaluation_cases WHERE workspace_id=? AND idempotency_key=?`, workspaceID, key)
	item, err := scanEvaluationCase(row)
	if errors.Is(err, sql.ErrNoRows) {
		return monitoring.EvaluationCase{}, false, nil
	}
	return item, err == nil, err
}

type rowScanner interface{ Scan(...any) error }

func scanTraceFeedback(row rowScanner) (monitoring.TraceFeedback, error) {
	var item monitoring.TraceFeedback
	var status string
	var traceStarted, created int64
	err := row.Scan(&item.ID, &item.Trace.TraceID, &item.Trace.Owner, &item.Trace.OwnerExecutionID, &item.Trace.ThreadID, &status, &traceStarted, &item.Rating, &item.Note, &item.CreatedBy, &created)
	item.Trace.Status = monitoring.TraceStatus(status)
	item.Trace.StartedAt = fromUnixNano(traceStarted)
	item.CreatedAt = fromUnixNano(created)
	return item, err
}

func scanEvaluationCase(row rowScanner) (monitoring.EvaluationCase, error) {
	var item monitoring.EvaluationCase
	var status string
	var traceStarted, created int64
	err := row.Scan(&item.ID, &item.Trace.TraceID, &item.Trace.Owner, &item.Trace.OwnerExecutionID, &item.Trace.ThreadID, &status, &traceStarted, &item.Status, &item.Reason, &item.CreatedBy, &created)
	item.Trace.Status = monitoring.TraceStatus(status)
	item.Trace.StartedAt = fromUnixNano(traceStarted)
	item.CreatedAt = fromUnixNano(created)
	return item, err
}

func fromUnixNano(value int64) time.Time { return time.Unix(0, value).UTC() }
