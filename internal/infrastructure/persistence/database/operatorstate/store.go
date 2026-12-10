package operatorstate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/base"
	storeschema "github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/database/schema"
	ormmigration "github.com/domainry/domainry-orm/migration"
	"github.com/domainry/domainry-orm/query"
)

type Store struct {
	db       base.Database
	renderer query.Renderer
}

func New(db base.Database, renderer query.Renderer) (*Store, error) {
	if db == nil || renderer == nil {
		return nil, errors.New("Monitor operator state database and dialect are required")
	}
	return &Store{db: db, renderer: renderer}, nil
}

func (store *Store) Initialize(ctx context.Context) error {
	migrations, err := storeschema.Migrations(store.renderer)
	if err != nil {
		return err
	}
	runner, err := ormmigration.NewRunner(store.db, store.renderer, ormmigration.Options{})
	if err != nil {
		return err
	}
	if err = runner.Apply(ctx, migrations); err != nil {
		return fmt.Errorf("initialize Monitor operator state: %w", err)
	}
	return nil
}

func (store *Store) Incident(ctx context.Context, principal monitoring.OperatorPrincipal, id string) (monitoring.IncidentRecord, bool, error) {
	return loadIncident(ctx, store.db, store.renderer, principal.TenantID, id)
}

func (store *Store) Acknowledge(ctx context.Context, command monitoring.IncidentAcknowledgeCommand, now time.Time) (monitoring.IncidentRecord, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return monitoring.IncidentRecord{}, err
	}
	defer tx.Rollback()
	if existing, found, loadErr := loadIncidentByAcknowledgementKey(ctx, tx, store.renderer, command.Principal.TenantID, command.IdempotencyKey); loadErr != nil {
		return monitoring.IncidentRecord{}, loadErr
	} else if found {
		if !sameIdentity(existing.Identity, command.Identity) || existing.AcknowledgementNote != command.Note || existing.AcknowledgedBy != command.Principal.SubjectID {
			return monitoring.IncidentRecord{}, monitoring.ErrOperatorStateConflict
		}
		return existing, tx.Commit()
	}
	id := command.Identity.ID()
	existing, found, err := loadIncident(ctx, tx, store.renderer, command.Principal.TenantID, id)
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
		statement, arguments, buildErr := query.NewInsertBuilder(store.renderer, storeschema.IncidentTable).Columns(
			"tenant_id", "incident_id", "fingerprint", "alert_name", "owner", "service", "started_at_ns", "acknowledged", "acknowledged_by", "acknowledged_at_ns", "acknowledgement_note", "acknowledgement_key", "created_at_ns", "updated_at_ns",
		).Values(command.Principal.TenantID, id, command.Identity.Fingerprint, command.Identity.AlertName, command.Identity.Owner, command.Identity.Service,
			command.Identity.StartedAt.UTC().UnixNano(), true, command.Principal.SubjectID, now.UnixNano(), command.Note, command.IdempotencyKey, now.UnixNano(), now.UnixNano()).Build()
		if buildErr != nil {
			return monitoring.IncidentRecord{}, buildErr
		}
		_, err = tx.ExecContext(ctx, statement, arguments...)
	} else {
		statement, arguments, buildErr := query.NewUpdateBuilder(store.renderer, storeschema.IncidentTable).
			Set("acknowledged", true).Set("acknowledged_by", command.Principal.SubjectID).Set("acknowledged_at_ns", now.UnixNano()).
			Set("acknowledgement_note", command.Note).Set("acknowledgement_key", command.IdempotencyKey).Set("updated_at_ns", now.UnixNano()).
			Where(query.And(query.Equal("tenant_id", command.Principal.TenantID), query.Equal("incident_id", id), query.Equal("acknowledged", false))).Build()
		if buildErr != nil {
			return monitoring.IncidentRecord{}, buildErr
		}
		_, err = tx.ExecContext(ctx, statement, arguments...)
	}
	if err != nil {
		return monitoring.IncidentRecord{}, classifyConstraint(err)
	}
	record, found, err := loadIncident(ctx, tx, store.renderer, command.Principal.TenantID, id)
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
	statement, arguments, buildErr := query.NewSelectBuilder(store.renderer, storeschema.IncidentNoteTable).
		Columns("incident_id", "body", "created_by").
		Where(query.And(query.Equal("tenant_id", command.Principal.TenantID), query.Equal("idempotency_key", command.IdempotencyKey))).Build()
	if buildErr != nil {
		return monitoring.IncidentRecord{}, buildErr
	}
	err = tx.QueryRowContext(ctx, statement, arguments...).Scan(&existingIncidentID, &existingBody, &existingBy)
	if err == nil {
		if existingIncidentID != command.Identity.ID() || existingBody != command.Body || existingBy != command.Principal.SubjectID {
			return monitoring.IncidentRecord{}, monitoring.ErrOperatorStateConflict
		}
		record, found, loadErr := loadIncident(ctx, tx, store.renderer, command.Principal.TenantID, existingIncidentID)
		if loadErr != nil || !found {
			return monitoring.IncidentRecord{}, errors.Join(loadErr, monitoring.ErrOperatorStateNotFound)
		}
		return record, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return monitoring.IncidentRecord{}, err
	}
	id := command.Identity.ID()
	if existing, found, loadErr := loadIncident(ctx, tx, store.renderer, command.Principal.TenantID, id); loadErr != nil {
		return monitoring.IncidentRecord{}, loadErr
	} else if found && !sameIdentity(existing.Identity, command.Identity) {
		return monitoring.IncidentRecord{}, monitoring.ErrOperatorStateConflict
	} else if !found {
		statement, arguments, buildErr = query.NewInsertBuilder(store.renderer, storeschema.IncidentTable).Columns(
			"tenant_id", "incident_id", "fingerprint", "alert_name", "owner", "service", "started_at_ns", "acknowledged", "acknowledgement_note", "created_at_ns", "updated_at_ns",
		).Values(command.Principal.TenantID, id, command.Identity.Fingerprint, command.Identity.AlertName, command.Identity.Owner, command.Identity.Service,
			command.Identity.StartedAt.UTC().UnixNano(), false, "", now.UnixNano(), now.UnixNano()).Build()
		if buildErr != nil {
			return monitoring.IncidentRecord{}, buildErr
		}
		_, err = tx.ExecContext(ctx, statement, arguments...)
		if err != nil {
			return monitoring.IncidentRecord{}, classifyConstraint(err)
		}
	}
	statement, arguments, buildErr = query.NewInsertBuilder(store.renderer, storeschema.IncidentNoteTable).Columns(
		"tenant_id", "note_id", "incident_id", "body", "created_by", "created_at_ns", "idempotency_key",
	).Values(command.Principal.TenantID, noteID, id, command.Body, command.Principal.SubjectID, now.UnixNano(), command.IdempotencyKey).Build()
	if buildErr != nil {
		return monitoring.IncidentRecord{}, buildErr
	}
	_, err = tx.ExecContext(ctx, statement, arguments...)
	if err != nil {
		return monitoring.IncidentRecord{}, classifyConstraint(err)
	}
	statement, arguments, buildErr = query.NewUpdateBuilder(store.renderer, storeschema.IncidentTable).Set("updated_at_ns", now.UnixNano()).
		Where(query.And(query.Equal("tenant_id", command.Principal.TenantID), query.Equal("incident_id", id))).Build()
	if buildErr != nil {
		return monitoring.IncidentRecord{}, buildErr
	}
	if _, err = tx.ExecContext(ctx, statement, arguments...); err != nil {
		return monitoring.IncidentRecord{}, err
	}
	record, found, err := loadIncident(ctx, tx, store.renderer, command.Principal.TenantID, id)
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
	existing, found, err := loadMaintenanceByCreateKey(ctx, tx, store.renderer, command.Principal.TenantID, command.IdempotencyKey)
	if err != nil {
		return monitoring.MaintenanceWindow{}, err
	}
	if found {
		if existing.Scope != command.Scope || !existing.StartsAt.Equal(command.StartsAt) || !existing.EndsAt.Equal(command.EndsAt) || existing.Reason != command.Reason || existing.Reference != command.Reference || existing.CreatedBy != command.Principal.SubjectID {
			return monitoring.MaintenanceWindow{}, monitoring.ErrOperatorStateConflict
		}
		return existing, tx.Commit()
	}
	statement, arguments, buildErr := query.NewInsertBuilder(store.renderer, storeschema.MaintenanceTable).Columns(
		"tenant_id", "maintenance_id", "owner", "service", "alert_name", "starts_at_ns", "ends_at_ns", "reason", "reference", "silence_id", "created_by", "created_at_ns", "create_key",
	).Values(command.Principal.TenantID, id, command.Scope.Owner, command.Scope.Service, command.Scope.AlertName,
		command.StartsAt.UTC().UnixNano(), command.EndsAt.UTC().UnixNano(), command.Reason, command.Reference, "", command.Principal.SubjectID, now.UnixNano(), command.IdempotencyKey).Build()
	if buildErr != nil {
		return monitoring.MaintenanceWindow{}, buildErr
	}
	_, err = tx.ExecContext(ctx, statement, arguments...)
	if err != nil {
		return monitoring.MaintenanceWindow{}, classifyConstraint(err)
	}
	window, found, err := loadMaintenance(ctx, tx, store.renderer, command.Principal.TenantID, id)
	if err != nil || !found {
		return monitoring.MaintenanceWindow{}, errors.Join(err, monitoring.ErrOperatorStateNotFound)
	}
	return window, tx.Commit()
}

func (store *Store) ActivateMaintenance(ctx context.Context, principal monitoring.OperatorPrincipal, id, silenceID string) (monitoring.MaintenanceWindow, error) {
	statement, arguments, err := query.NewUpdateBuilder(store.renderer, storeschema.MaintenanceTable).Set("silence_id", silenceID).
		Where(query.And(
			query.Equal("tenant_id", principal.TenantID), query.Equal("maintenance_id", id),
			query.Or(query.Equal("silence_id", ""), query.Equal("silence_id", silenceID)),
		)).Build()
	if err != nil {
		return monitoring.MaintenanceWindow{}, err
	}
	result, err := store.db.ExecContext(ctx, statement, arguments...)
	if err != nil {
		return monitoring.MaintenanceWindow{}, err
	}
	rows, _ := result.RowsAffected()
	if rows == 0 {
		return monitoring.MaintenanceWindow{}, monitoring.ErrOperatorStateConflict
	}
	window, found, err := loadMaintenance(ctx, store.db, store.renderer, principal.TenantID, id)
	if err != nil || !found {
		return monitoring.MaintenanceWindow{}, errors.Join(err, monitoring.ErrOperatorStateNotFound)
	}
	return window, nil
}

func (store *Store) Maintenance(ctx context.Context, principal monitoring.OperatorPrincipal, id string) (monitoring.MaintenanceWindow, bool, error) {
	return loadMaintenance(ctx, store.db, store.renderer, principal.TenantID, id)
}

func (store *Store) CancelMaintenance(ctx context.Context, command monitoring.MaintenanceCancelCommand, now time.Time) (monitoring.MaintenanceWindow, error) {
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return monitoring.MaintenanceWindow{}, err
	}
	defer tx.Rollback()
	window, found, err := loadMaintenance(ctx, tx, store.renderer, command.Principal.TenantID, command.ID)
	if err != nil {
		return monitoring.MaintenanceWindow{}, err
	}
	if !found {
		return monitoring.MaintenanceWindow{}, monitoring.ErrOperatorStateNotFound
	}
	if !window.CancelledAt.IsZero() {
		var key, by string
		statement, arguments, buildErr := query.NewSelectBuilder(store.renderer, storeschema.MaintenanceTable).Columns("cancel_key", "cancelled_by").
			Where(query.And(query.Equal("tenant_id", command.Principal.TenantID), query.Equal("maintenance_id", command.ID))).Build()
		if buildErr != nil {
			return monitoring.MaintenanceWindow{}, buildErr
		}
		if err = tx.QueryRowContext(ctx, statement, arguments...).Scan(&key, &by); err != nil {
			return monitoring.MaintenanceWindow{}, err
		}
		if key != command.IdempotencyKey || by != command.Principal.SubjectID {
			return monitoring.MaintenanceWindow{}, monitoring.ErrOperatorStateConflict
		}
		return window, tx.Commit()
	}
	statement, arguments, buildErr := query.NewUpdateBuilder(store.renderer, storeschema.MaintenanceTable).
		Set("cancelled_by", command.Principal.SubjectID).Set("cancelled_at_ns", now.UnixNano()).Set("cancel_key", command.IdempotencyKey).
		Where(query.And(query.Equal("tenant_id", command.Principal.TenantID), query.Equal("maintenance_id", command.ID), query.IsNull("cancelled_at_ns"))).Build()
	if buildErr != nil {
		return monitoring.MaintenanceWindow{}, buildErr
	}
	_, err = tx.ExecContext(ctx, statement, arguments...)
	if err != nil {
		return monitoring.MaintenanceWindow{}, classifyConstraint(err)
	}
	window, found, err = loadMaintenance(ctx, tx, store.renderer, command.Principal.TenantID, command.ID)
	if err != nil || !found {
		return monitoring.MaintenanceWindow{}, errors.Join(err, monitoring.ErrOperatorStateNotFound)
	}
	return window, tx.Commit()
}

func (store *Store) Snapshot(ctx context.Context, principal monitoring.OperatorPrincipal, limit int) ([]monitoring.IncidentRecord, []monitoring.MaintenanceWindow, error) {
	statement, arguments, err := query.NewSelectBuilder(store.renderer, storeschema.IncidentTable).Columns("incident_id").
		Where(query.Equal("tenant_id", principal.TenantID)).OrderBy(query.Descending("updated_at_ns")).Limit(limit).Build()
	if err != nil {
		return nil, nil, err
	}
	incidentRows, err := store.db.QueryContext(ctx, statement, arguments...)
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
		record, found, loadErr := loadIncident(ctx, store.db, store.renderer, principal.TenantID, id)
		if loadErr != nil || !found {
			return nil, nil, errors.Join(loadErr, monitoring.ErrOperatorStateNotFound)
		}
		incidents = append(incidents, record)
	}
	statement, arguments, err = query.NewSelectBuilder(store.renderer, storeschema.MaintenanceTable).Columns("maintenance_id").
		Where(query.Equal("tenant_id", principal.TenantID)).OrderBy(query.Descending("created_at_ns")).Limit(limit).Build()
	if err != nil {
		return nil, nil, err
	}
	maintenanceRows, err := store.db.QueryContext(ctx, statement, arguments...)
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
		window, found, loadErr := loadMaintenance(ctx, store.db, store.renderer, principal.TenantID, id)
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

func loadIncident(ctx context.Context, db queryer, renderer query.Renderer, tenantID, id string) (monitoring.IncidentRecord, bool, error) {
	var record monitoring.IncidentRecord
	var fingerprint, alertName, owner, service, note string
	var acknowledgedBy sql.NullString
	var startedNS, acknowledgedAtNS, createdNS, updatedNS sql.NullInt64
	var acknowledged bool
	statement, arguments, err := query.NewSelectBuilder(renderer, storeschema.IncidentTable).
		Columns("fingerprint", "alert_name", "owner", "service", "started_at_ns", "acknowledged", "acknowledged_by", "acknowledged_at_ns", "acknowledgement_note", "created_at_ns", "updated_at_ns").
		Where(query.And(query.Equal("tenant_id", tenantID), query.Equal("incident_id", id))).Build()
	if err != nil {
		return monitoring.IncidentRecord{}, false, err
	}
	err = db.QueryRowContext(ctx, statement, arguments...).
		Scan(&fingerprint, &alertName, &owner, &service, &startedNS, &acknowledged, &acknowledgedBy, &acknowledgedAtNS, &note, &createdNS, &updatedNS)
	if errors.Is(err, sql.ErrNoRows) {
		return monitoring.IncidentRecord{}, false, nil
	}
	if err != nil {
		return monitoring.IncidentRecord{}, false, err
	}
	record = monitoring.IncidentRecord{ID: id, Identity: monitoring.IncidentIdentity{Fingerprint: fingerprint, AlertName: alertName, Owner: owner, Service: service, StartedAt: fromNS(startedNS)},
		Acknowledged: acknowledged, AcknowledgedBy: acknowledgedBy.String, AcknowledgedAt: fromNS(acknowledgedAtNS), AcknowledgementNote: note, CreatedAt: fromNS(createdNS), UpdatedAt: fromNS(updatedNS), Notes: []monitoring.IncidentNote{}}
	statement, arguments, err = query.NewSelectBuilder(renderer, storeschema.IncidentNoteTable).Columns("note_id", "body", "created_by", "created_at_ns").
		Where(query.And(query.Equal("tenant_id", tenantID), query.Equal("incident_id", id))).
		OrderBy(query.Ascending("created_at_ns"), query.Ascending("note_id")).Build()
	if err != nil {
		return monitoring.IncidentRecord{}, false, err
	}
	rows, err := db.QueryContext(ctx, statement, arguments...)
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

func loadIncidentByAcknowledgementKey(ctx context.Context, db queryer, renderer query.Renderer, tenantID, key string) (monitoring.IncidentRecord, bool, error) {
	var id string
	statement, arguments, err := query.NewSelectBuilder(renderer, storeschema.IncidentTable).Columns("incident_id").
		Where(query.And(query.Equal("tenant_id", tenantID), query.Equal("acknowledgement_key", key))).Build()
	if err != nil {
		return monitoring.IncidentRecord{}, false, err
	}
	err = db.QueryRowContext(ctx, statement, arguments...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return monitoring.IncidentRecord{}, false, nil
	}
	if err != nil {
		return monitoring.IncidentRecord{}, false, err
	}
	return loadIncident(ctx, db, renderer, tenantID, id)
}

func loadMaintenance(ctx context.Context, db queryer, renderer query.Renderer, tenantID, id string) (monitoring.MaintenanceWindow, bool, error) {
	var window monitoring.MaintenanceWindow
	var cancelledBy sql.NullString
	var starts, ends, created, cancelled sql.NullInt64
	statement, arguments, err := query.NewSelectBuilder(renderer, storeschema.MaintenanceTable).
		Columns("owner", "service", "alert_name", "starts_at_ns", "ends_at_ns", "reason", "reference", "silence_id", "created_by", "created_at_ns", "cancelled_by", "cancelled_at_ns").
		Where(query.And(query.Equal("tenant_id", tenantID), query.Equal("maintenance_id", id))).Build()
	if err != nil {
		return monitoring.MaintenanceWindow{}, false, err
	}
	err = db.QueryRowContext(ctx, statement, arguments...).
		Scan(&window.Scope.Owner, &window.Scope.Service, &window.Scope.AlertName, &starts, &ends, &window.Reason, &window.Reference, &window.SilenceID, &window.CreatedBy, &created, &cancelledBy, &cancelled)
	if errors.Is(err, sql.ErrNoRows) {
		return monitoring.MaintenanceWindow{}, false, nil
	}
	if err != nil {
		return monitoring.MaintenanceWindow{}, false, err
	}
	window.ID = id
	window.CancelledBy = cancelledBy.String
	window.StartsAt, window.EndsAt, window.CreatedAt, window.CancelledAt = fromNS(starts), fromNS(ends), fromNS(created), fromNS(cancelled)
	return window, true, nil
}

func loadMaintenanceByCreateKey(ctx context.Context, db queryer, renderer query.Renderer, tenantID, key string) (monitoring.MaintenanceWindow, bool, error) {
	var id string
	statement, arguments, err := query.NewSelectBuilder(renderer, storeschema.MaintenanceTable).Columns("maintenance_id").
		Where(query.And(query.Equal("tenant_id", tenantID), query.Equal("create_key", key))).Build()
	if err != nil {
		return monitoring.MaintenanceWindow{}, false, err
	}
	err = db.QueryRowContext(ctx, statement, arguments...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return monitoring.MaintenanceWindow{}, false, nil
	}
	if err != nil {
		return monitoring.MaintenanceWindow{}, false, err
	}
	return loadMaintenance(ctx, db, renderer, tenantID, id)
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
