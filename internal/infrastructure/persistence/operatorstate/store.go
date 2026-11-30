package operatorstate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

const schema = `
CREATE TABLE IF NOT EXISTS _monitor_incidents (
  workspace_id TEXT NOT NULL,
  id TEXT NOT NULL,
  fingerprint TEXT NOT NULL,
  alert_name TEXT NOT NULL,
  owner TEXT NOT NULL,
  service TEXT NOT NULL,
  started_at_ns INTEGER NOT NULL,
  acknowledged INTEGER NOT NULL DEFAULT 0 CHECK (acknowledged IN (0, 1)),
  acknowledged_by TEXT,
  acknowledged_at_ns INTEGER,
  acknowledgement_note TEXT NOT NULL DEFAULT '',
  acknowledgement_key TEXT,
  created_at_ns INTEGER NOT NULL,
  updated_at_ns INTEGER NOT NULL,
  PRIMARY KEY (workspace_id, id),
  UNIQUE (workspace_id, acknowledgement_key)
);
CREATE TABLE IF NOT EXISTS _monitor_incident_notes (
  workspace_id TEXT NOT NULL,
  id TEXT NOT NULL,
  incident_id TEXT NOT NULL,
  body TEXT NOT NULL,
  created_by TEXT NOT NULL,
  created_at_ns INTEGER NOT NULL,
  idempotency_key TEXT NOT NULL,
  PRIMARY KEY (workspace_id, id),
  UNIQUE (workspace_id, idempotency_key),
  FOREIGN KEY (workspace_id, incident_id) REFERENCES _monitor_incidents(workspace_id, id) ON DELETE RESTRICT
);
CREATE TABLE IF NOT EXISTS _monitor_maintenance_windows (
  workspace_id TEXT NOT NULL,
  id TEXT NOT NULL,
  owner TEXT NOT NULL,
  service TEXT NOT NULL,
  alert_name TEXT NOT NULL,
  starts_at_ns INTEGER NOT NULL,
  ends_at_ns INTEGER NOT NULL,
  reason TEXT NOT NULL,
  reference TEXT NOT NULL,
  silence_id TEXT NOT NULL DEFAULT '',
  created_by TEXT NOT NULL,
  created_at_ns INTEGER NOT NULL,
  create_key TEXT NOT NULL,
  cancelled_by TEXT,
  cancelled_at_ns INTEGER,
  cancel_key TEXT,
  PRIMARY KEY (workspace_id, id),
  UNIQUE (workspace_id, create_key),
  UNIQUE (workspace_id, cancel_key)
);
CREATE TABLE IF NOT EXISTS _monitor_trace_feedback (
  workspace_id TEXT NOT NULL,
  id TEXT NOT NULL,
  trace_id TEXT NOT NULL,
  owner TEXT NOT NULL,
  owner_execution_id TEXT NOT NULL,
  thread_id TEXT NOT NULL,
  trace_status TEXT NOT NULL CHECK (trace_status IN ('ok', 'error', 'unknown')),
  trace_started_at_ns INTEGER NOT NULL,
  rating TEXT NOT NULL CHECK (rating IN ('positive', 'negative')),
  note TEXT NOT NULL,
  created_by TEXT NOT NULL,
  created_at_ns INTEGER NOT NULL,
  idempotency_key TEXT NOT NULL,
  PRIMARY KEY (workspace_id, id),
  UNIQUE (workspace_id, idempotency_key)
);
CREATE TABLE IF NOT EXISTS _monitor_evaluation_cases (
  workspace_id TEXT NOT NULL,
  id TEXT NOT NULL,
  trace_id TEXT NOT NULL,
  owner TEXT NOT NULL,
  owner_execution_id TEXT NOT NULL,
  thread_id TEXT NOT NULL,
  trace_status TEXT NOT NULL CHECK (trace_status = 'error'),
  trace_started_at_ns INTEGER NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('open')),
  reason TEXT NOT NULL,
  created_by TEXT NOT NULL,
  created_at_ns INTEGER NOT NULL,
  idempotency_key TEXT NOT NULL,
  PRIMARY KEY (workspace_id, id),
  UNIQUE (workspace_id, idempotency_key)
);
CREATE INDEX IF NOT EXISTS _monitor_incidents_recent ON _monitor_incidents(workspace_id, updated_at_ns DESC);
CREATE INDEX IF NOT EXISTS _monitor_maintenance_recent ON _monitor_maintenance_windows(workspace_id, created_at_ns DESC);
CREATE INDEX IF NOT EXISTS _monitor_trace_feedback_recent ON _monitor_trace_feedback(workspace_id, created_at_ns DESC);
CREATE INDEX IF NOT EXISTS _monitor_evaluation_cases_recent ON _monitor_evaluation_cases(workspace_id, created_at_ns DESC);
`

type Store struct{ db *sql.DB }

func New(db *sql.DB) (*Store, error) {
	if db == nil {
		return nil, errors.New("Monitor operator state database is required")
	}
	return &Store{db: db}, nil
}

func (store *Store) Initialize(ctx context.Context) error {
	if _, err := store.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("initialize Monitor operator state: %w", err)
	}
	return nil
}

func (store *Store) Incident(ctx context.Context, principal monitoring.OperatorPrincipal, id string) (monitoring.IncidentRecord, bool, error) {
	return loadIncident(ctx, store.db, principal.WorkspaceID, id)
}

func (store *Store) Acknowledge(ctx context.Context, command monitoring.IncidentAcknowledgeCommand, now time.Time) (monitoring.IncidentRecord, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return monitoring.IncidentRecord{}, err
	}
	defer tx.Rollback()
	if existing, found, loadErr := loadIncidentByAcknowledgementKey(ctx, tx, command.Principal.WorkspaceID, command.IdempotencyKey); loadErr != nil {
		return monitoring.IncidentRecord{}, loadErr
	} else if found {
		if !sameIdentity(existing.Identity, command.Identity) || existing.AcknowledgementNote != command.Note || existing.AcknowledgedBy != command.Principal.SubjectID {
			return monitoring.IncidentRecord{}, monitoring.ErrOperatorStateConflict
		}
		return existing, tx.Commit()
	}
	id := command.Identity.ID()
	existing, found, err := loadIncident(ctx, tx, command.Principal.WorkspaceID, id)
	if err != nil {
		return monitoring.IncidentRecord{}, err
	}
	if found && existing.Acknowledged {
		return monitoring.IncidentRecord{}, monitoring.ErrOperatorStateConflict
	}
	if found && !sameIdentity(existing.Identity, command.Identity) {
		return monitoring.IncidentRecord{}, monitoring.ErrOperatorStateConflict
	}
	if !found {
		_, err = tx.ExecContext(ctx, `INSERT INTO _monitor_incidents
      (workspace_id,id,fingerprint,alert_name,owner,service,started_at_ns,acknowledged,acknowledged_by,acknowledged_at_ns,acknowledgement_note,acknowledgement_key,created_at_ns,updated_at_ns)
      VALUES(?,?,?,?,?,?,?,1,?,?,?,?,?,?)`, command.Principal.WorkspaceID, id, command.Identity.Fingerprint, command.Identity.AlertName, command.Identity.Owner, command.Identity.Service,
			command.Identity.StartedAt.UTC().UnixNano(), command.Principal.SubjectID, now.UnixNano(), command.Note, command.IdempotencyKey, now.UnixNano(), now.UnixNano())
	} else {
		_, err = tx.ExecContext(ctx, `UPDATE _monitor_incidents SET acknowledged=1,acknowledged_by=?,acknowledged_at_ns=?,acknowledgement_note=?,acknowledgement_key=?,updated_at_ns=? WHERE workspace_id=? AND id=? AND acknowledged=0`,
			command.Principal.SubjectID, now.UnixNano(), command.Note, command.IdempotencyKey, now.UnixNano(), command.Principal.WorkspaceID, id)
	}
	if err != nil {
		return monitoring.IncidentRecord{}, classifyConstraint(err)
	}
	record, found, err := loadIncident(ctx, tx, command.Principal.WorkspaceID, id)
	if err != nil || !found {
		return monitoring.IncidentRecord{}, errors.Join(err, monitoring.ErrOperatorStateNotFound)
	}
	return record, tx.Commit()
}

func (store *Store) AddNote(ctx context.Context, command monitoring.IncidentNoteCommand, noteID string, now time.Time) (monitoring.IncidentRecord, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return monitoring.IncidentRecord{}, err
	}
	defer tx.Rollback()
	var existingIncidentID, existingBody, existingBy string
	err = tx.QueryRowContext(ctx, `SELECT incident_id,body,created_by FROM _monitor_incident_notes WHERE workspace_id=? AND idempotency_key=?`, command.Principal.WorkspaceID, command.IdempotencyKey).
		Scan(&existingIncidentID, &existingBody, &existingBy)
	if err == nil {
		if existingIncidentID != command.Identity.ID() || existingBody != command.Body || existingBy != command.Principal.SubjectID {
			return monitoring.IncidentRecord{}, monitoring.ErrOperatorStateConflict
		}
		record, found, loadErr := loadIncident(ctx, tx, command.Principal.WorkspaceID, existingIncidentID)
		if loadErr != nil || !found {
			return monitoring.IncidentRecord{}, errors.Join(loadErr, monitoring.ErrOperatorStateNotFound)
		}
		return record, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return monitoring.IncidentRecord{}, err
	}
	id := command.Identity.ID()
	if existing, found, loadErr := loadIncident(ctx, tx, command.Principal.WorkspaceID, id); loadErr != nil {
		return monitoring.IncidentRecord{}, loadErr
	} else if found && !sameIdentity(existing.Identity, command.Identity) {
		return monitoring.IncidentRecord{}, monitoring.ErrOperatorStateConflict
	} else if !found {
		_, err = tx.ExecContext(ctx, `INSERT INTO _monitor_incidents
      (workspace_id,id,fingerprint,alert_name,owner,service,started_at_ns,created_at_ns,updated_at_ns)
      VALUES(?,?,?,?,?,?,?,?,?)`, command.Principal.WorkspaceID, id, command.Identity.Fingerprint, command.Identity.AlertName, command.Identity.Owner, command.Identity.Service,
			command.Identity.StartedAt.UTC().UnixNano(), now.UnixNano(), now.UnixNano())
		if err != nil {
			return monitoring.IncidentRecord{}, classifyConstraint(err)
		}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO _monitor_incident_notes(workspace_id,id,incident_id,body,created_by,created_at_ns,idempotency_key) VALUES(?,?,?,?,?,?,?)`,
		command.Principal.WorkspaceID, noteID, id, command.Body, command.Principal.SubjectID, now.UnixNano(), command.IdempotencyKey)
	if err != nil {
		return monitoring.IncidentRecord{}, classifyConstraint(err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE _monitor_incidents SET updated_at_ns=? WHERE workspace_id=? AND id=?`, now.UnixNano(), command.Principal.WorkspaceID, id); err != nil {
		return monitoring.IncidentRecord{}, err
	}
	record, found, err := loadIncident(ctx, tx, command.Principal.WorkspaceID, id)
	if err != nil || !found {
		return monitoring.IncidentRecord{}, errors.Join(err, monitoring.ErrOperatorStateNotFound)
	}
	return record, tx.Commit()
}

func (store *Store) ReserveMaintenance(ctx context.Context, command monitoring.MaintenanceCreateCommand, id string, now time.Time) (monitoring.MaintenanceWindow, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return monitoring.MaintenanceWindow{}, err
	}
	defer tx.Rollback()
	existing, found, err := loadMaintenanceByCreateKey(ctx, tx, command.Principal.WorkspaceID, command.IdempotencyKey)
	if err != nil {
		return monitoring.MaintenanceWindow{}, err
	}
	if found {
		if existing.Scope != command.Scope || !existing.StartsAt.Equal(command.StartsAt) || !existing.EndsAt.Equal(command.EndsAt) || existing.Reason != command.Reason || existing.Reference != command.Reference || existing.CreatedBy != command.Principal.SubjectID {
			return monitoring.MaintenanceWindow{}, monitoring.ErrOperatorStateConflict
		}
		return existing, tx.Commit()
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO _monitor_maintenance_windows
    (workspace_id,id,owner,service,alert_name,starts_at_ns,ends_at_ns,reason,reference,created_by,created_at_ns,create_key)
    VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, command.Principal.WorkspaceID, id, command.Scope.Owner, command.Scope.Service, command.Scope.AlertName,
		command.StartsAt.UTC().UnixNano(), command.EndsAt.UTC().UnixNano(), command.Reason, command.Reference, command.Principal.SubjectID, now.UnixNano(), command.IdempotencyKey)
	if err != nil {
		return monitoring.MaintenanceWindow{}, classifyConstraint(err)
	}
	window, found, err := loadMaintenance(ctx, tx, command.Principal.WorkspaceID, id)
	if err != nil || !found {
		return monitoring.MaintenanceWindow{}, errors.Join(err, monitoring.ErrOperatorStateNotFound)
	}
	return window, tx.Commit()
}

func (store *Store) ActivateMaintenance(ctx context.Context, principal monitoring.OperatorPrincipal, id, silenceID string) (monitoring.MaintenanceWindow, error) {
	result, err := store.db.ExecContext(ctx, `UPDATE _monitor_maintenance_windows SET silence_id=? WHERE workspace_id=? AND id=? AND (silence_id='' OR silence_id=?)`, silenceID, principal.WorkspaceID, id, silenceID)
	if err != nil {
		return monitoring.MaintenanceWindow{}, err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return monitoring.MaintenanceWindow{}, monitoring.ErrOperatorStateConflict
	}
	window, found, err := loadMaintenance(ctx, store.db, principal.WorkspaceID, id)
	if err != nil || !found {
		return monitoring.MaintenanceWindow{}, errors.Join(err, monitoring.ErrOperatorStateNotFound)
	}
	return window, nil
}

func (store *Store) Maintenance(ctx context.Context, principal monitoring.OperatorPrincipal, id string) (monitoring.MaintenanceWindow, bool, error) {
	return loadMaintenance(ctx, store.db, principal.WorkspaceID, id)
}

func (store *Store) CancelMaintenance(ctx context.Context, command monitoring.MaintenanceCancelCommand, now time.Time) (monitoring.MaintenanceWindow, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return monitoring.MaintenanceWindow{}, err
	}
	defer tx.Rollback()
	window, found, err := loadMaintenance(ctx, tx, command.Principal.WorkspaceID, command.ID)
	if err != nil {
		return monitoring.MaintenanceWindow{}, err
	}
	if !found {
		return monitoring.MaintenanceWindow{}, monitoring.ErrOperatorStateNotFound
	}
	if !window.CancelledAt.IsZero() {
		var key, by string
		if err = tx.QueryRowContext(ctx, `SELECT cancel_key,cancelled_by FROM _monitor_maintenance_windows WHERE workspace_id=? AND id=?`, command.Principal.WorkspaceID, command.ID).Scan(&key, &by); err != nil {
			return monitoring.MaintenanceWindow{}, err
		}
		if key != command.IdempotencyKey || by != command.Principal.SubjectID {
			return monitoring.MaintenanceWindow{}, monitoring.ErrOperatorStateConflict
		}
		return window, tx.Commit()
	}
	_, err = tx.ExecContext(ctx, `UPDATE _monitor_maintenance_windows SET cancelled_by=?,cancelled_at_ns=?,cancel_key=? WHERE workspace_id=? AND id=? AND cancelled_at_ns IS NULL`,
		command.Principal.SubjectID, now.UnixNano(), command.IdempotencyKey, command.Principal.WorkspaceID, command.ID)
	if err != nil {
		return monitoring.MaintenanceWindow{}, classifyConstraint(err)
	}
	window, found, err = loadMaintenance(ctx, tx, command.Principal.WorkspaceID, command.ID)
	if err != nil || !found {
		return monitoring.MaintenanceWindow{}, errors.Join(err, monitoring.ErrOperatorStateNotFound)
	}
	return window, tx.Commit()
}

func (store *Store) Snapshot(ctx context.Context, principal monitoring.OperatorPrincipal, limit int) ([]monitoring.IncidentRecord, []monitoring.MaintenanceWindow, error) {
	incidentRows, err := store.db.QueryContext(ctx, `SELECT id FROM _monitor_incidents WHERE workspace_id=? ORDER BY updated_at_ns DESC LIMIT ?`, principal.WorkspaceID, limit)
	if err != nil {
		return nil, nil, err
	}
	var incidentIDs []string
	for incidentRows.Next() {
		var id string
		if err = incidentRows.Scan(&id); err != nil {
			incidentRows.Close()
			return nil, nil, err
		}
		incidentIDs = append(incidentIDs, id)
	}
	err = incidentRows.Close()
	if err != nil {
		return nil, nil, err
	}
	incidents := make([]monitoring.IncidentRecord, 0, len(incidentIDs))
	for _, id := range incidentIDs {
		record, found, loadErr := loadIncident(ctx, store.db, principal.WorkspaceID, id)
		if loadErr != nil || !found {
			return nil, nil, errors.Join(loadErr, monitoring.ErrOperatorStateNotFound)
		}
		incidents = append(incidents, record)
	}
	maintenanceRows, err := store.db.QueryContext(ctx, `SELECT id FROM _monitor_maintenance_windows WHERE workspace_id=? ORDER BY created_at_ns DESC LIMIT ?`, principal.WorkspaceID, limit)
	if err != nil {
		return nil, nil, err
	}
	var maintenanceIDs []string
	for maintenanceRows.Next() {
		var id string
		if err = maintenanceRows.Scan(&id); err != nil {
			maintenanceRows.Close()
			return nil, nil, err
		}
		maintenanceIDs = append(maintenanceIDs, id)
	}
	if err = maintenanceRows.Err(); err != nil {
		maintenanceRows.Close()
		return nil, nil, err
	}
	if err = maintenanceRows.Close(); err != nil {
		return nil, nil, err
	}
	windows := make([]monitoring.MaintenanceWindow, 0, len(maintenanceIDs))
	for _, id := range maintenanceIDs {
		window, found, loadErr := loadMaintenance(ctx, store.db, principal.WorkspaceID, id)
		if loadErr != nil || !found {
			return nil, nil, errors.Join(loadErr, monitoring.ErrOperatorStateNotFound)
		}
		windows = append(windows, window)
	}
	return incidents, windows, nil
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func loadIncident(ctx context.Context, db queryer, workspaceID, id string) (monitoring.IncidentRecord, bool, error) {
	var record monitoring.IncidentRecord
	var fingerprint, alertName, owner, service, acknowledgedBy, note string
	var startedNS, acknowledgedAtNS, createdNS, updatedNS sql.NullInt64
	var acknowledged bool
	err := db.QueryRowContext(ctx, `SELECT fingerprint,alert_name,owner,service,started_at_ns,acknowledged,COALESCE(acknowledged_by,''),acknowledged_at_ns,acknowledgement_note,created_at_ns,updated_at_ns FROM _monitor_incidents WHERE workspace_id=? AND id=?`, workspaceID, id).
		Scan(&fingerprint, &alertName, &owner, &service, &startedNS, &acknowledged, &acknowledgedBy, &acknowledgedAtNS, &note, &createdNS, &updatedNS)
	if errors.Is(err, sql.ErrNoRows) {
		return monitoring.IncidentRecord{}, false, nil
	}
	if err != nil {
		return monitoring.IncidentRecord{}, false, err
	}
	record = monitoring.IncidentRecord{ID: id, Identity: monitoring.IncidentIdentity{Fingerprint: fingerprint, AlertName: alertName, Owner: owner, Service: service, StartedAt: fromNS(startedNS)},
		Acknowledged: acknowledged, AcknowledgedBy: acknowledgedBy, AcknowledgedAt: fromNS(acknowledgedAtNS), AcknowledgementNote: note, CreatedAt: fromNS(createdNS), UpdatedAt: fromNS(updatedNS), Notes: []monitoring.IncidentNote{}}
	rows, err := db.QueryContext(ctx, `SELECT id,body,created_by,created_at_ns FROM _monitor_incident_notes WHERE workspace_id=? AND incident_id=? ORDER BY created_at_ns,id`, workspaceID, id)
	if err != nil {
		return monitoring.IncidentRecord{}, false, err
	}
	defer rows.Close()
	for rows.Next() {
		var item monitoring.IncidentNote
		var created int64
		if err = rows.Scan(&item.ID, &item.Body, &item.CreatedBy, &created); err != nil {
			return monitoring.IncidentRecord{}, false, err
		}
		item.CreatedAt = time.Unix(0, created).UTC()
		record.Notes = append(record.Notes, item)
	}
	return record, true, rows.Err()
}

func loadIncidentByAcknowledgementKey(ctx context.Context, db queryer, workspaceID, key string) (monitoring.IncidentRecord, bool, error) {
	var id string
	err := db.QueryRowContext(ctx, `SELECT id FROM _monitor_incidents WHERE workspace_id=? AND acknowledgement_key=?`, workspaceID, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return monitoring.IncidentRecord{}, false, nil
	}
	if err != nil {
		return monitoring.IncidentRecord{}, false, err
	}
	return loadIncident(ctx, db, workspaceID, id)
}

func loadMaintenance(ctx context.Context, db queryer, workspaceID, id string) (monitoring.MaintenanceWindow, bool, error) {
	var window monitoring.MaintenanceWindow
	var starts, ends, created, cancelled sql.NullInt64
	err := db.QueryRowContext(ctx, `SELECT owner,service,alert_name,starts_at_ns,ends_at_ns,reason,reference,silence_id,created_by,created_at_ns,COALESCE(cancelled_by,''),cancelled_at_ns FROM _monitor_maintenance_windows WHERE workspace_id=? AND id=?`, workspaceID, id).
		Scan(&window.Scope.Owner, &window.Scope.Service, &window.Scope.AlertName, &starts, &ends, &window.Reason, &window.Reference, &window.SilenceID, &window.CreatedBy, &created, &window.CancelledBy, &cancelled)
	if errors.Is(err, sql.ErrNoRows) {
		return monitoring.MaintenanceWindow{}, false, nil
	}
	if err != nil {
		return monitoring.MaintenanceWindow{}, false, err
	}
	window.ID = id
	window.StartsAt, window.EndsAt, window.CreatedAt, window.CancelledAt = fromNS(starts), fromNS(ends), fromNS(created), fromNS(cancelled)
	return window, true, nil
}

func loadMaintenanceByCreateKey(ctx context.Context, db queryer, workspaceID, key string) (monitoring.MaintenanceWindow, bool, error) {
	var id string
	err := db.QueryRowContext(ctx, `SELECT id FROM _monitor_maintenance_windows WHERE workspace_id=? AND create_key=?`, workspaceID, key).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return monitoring.MaintenanceWindow{}, false, nil
	}
	if err != nil {
		return monitoring.MaintenanceWindow{}, false, err
	}
	return loadMaintenance(ctx, db, workspaceID, id)
}

func fromNS(value sql.NullInt64) time.Time {
	if !value.Valid {
		return time.Time{}
	}
	return time.Unix(0, value.Int64).UTC()
}

func sameIdentity(left, right monitoring.IncidentIdentity) bool {
	return left.Fingerprint == right.Fingerprint && left.AlertName == right.AlertName && left.Owner == right.Owner && left.Service == right.Service && left.StartedAt.Equal(right.StartedAt)
}

func classifyConstraint(err error) error {
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "constraint") {
		return errors.Join(monitoring.ErrOperatorStateConflict, err)
	}
	return err
}
