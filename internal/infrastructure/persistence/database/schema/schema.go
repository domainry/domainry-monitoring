package schema

import (
	"fmt"

	ormmigration "github.com/domainry/domainry-orm/migration"
	"github.com/domainry/domainry-orm/query"
	ormschema "github.com/domainry/domainry-orm/schema"
)

const (
	SchemaVersion       uint = 1
	MigrationOwner           = "monitoring"
	IncidentTable            = "_monitor_incidents"
	IncidentNoteTable        = "_monitor_incident_notes"
	MaintenanceTable         = "_monitor_maintenance_windows"
	TraceFeedbackTable       = "_monitor_trace_feedback"
	EvaluationCaseTable      = "_monitor_evaluation_cases"
)

func Migrations(renderer query.Renderer) ([]ormmigration.Migration, error) {
	if renderer == nil {
		return nil, fmt.Errorf("Monitor schema renderer is required")
	}
	statements := make([]string, 0, 9)
	tables := []*ormschema.TableBuilder{
		ormschema.NewTable(renderer, IncidentTable).Columns(
			physicalID(), identity("incident_id"), tenantID(),
			required("fingerprint", ormschema.TextKey(128)), required("alert_name", ormschema.TextKey(128)),
			required("owner", ormschema.TextKey(128)), required("service", ormschema.TextKey(128)),
			required("started_at_ns", ormschema.BigInt()), required("acknowledged", ormschema.Boolean()),
			optional("acknowledged_by", ormschema.TextKey(256)), optional("acknowledged_at_ns", ormschema.BigInt()),
			required("acknowledgement_note", ormschema.LongText()), optional("acknowledgement_key", ormschema.TextKey(256)),
			required("created_at_ns", ormschema.BigInt()), required("updated_at_ns", ormschema.BigInt()),
		).PrimaryKey("id").Unique("tenant_id", "incident_id").Unique("tenant_id", "acknowledgement_key"),
		ormschema.NewTable(renderer, IncidentNoteTable).Columns(
			physicalID(), identity("note_id"), tenantID(), required("incident_id", ormschema.TextKey(128)),
			required("body", ormschema.LongText()), required("created_by", ormschema.TextKey(256)),
			required("created_at_ns", ormschema.BigInt()), required("idempotency_key", ormschema.TextKey(256)),
		).PrimaryKey("id").Unique("tenant_id", "note_id").Unique("tenant_id", "idempotency_key"),
		ormschema.NewTable(renderer, MaintenanceTable).Columns(
			physicalID(), identity("maintenance_id"), tenantID(), required("owner", ormschema.TextKey(128)),
			required("service", ormschema.TextKey(128)), required("alert_name", ormschema.TextKey(128)),
			required("starts_at_ns", ormschema.BigInt()), required("ends_at_ns", ormschema.BigInt()),
			required("reason", ormschema.LongText()), required("reference", ormschema.TextKey(256)),
			required("silence_id", ormschema.TextKey(256)), required("created_by", ormschema.TextKey(256)),
			required("created_at_ns", ormschema.BigInt()), required("create_key", ormschema.TextKey(256)),
			optional("cancelled_by", ormschema.TextKey(256)), optional("cancelled_at_ns", ormschema.BigInt()), optional("cancel_key", ormschema.TextKey(256)),
		).PrimaryKey("id").Unique("tenant_id", "maintenance_id").Unique("tenant_id", "create_key").Unique("tenant_id", "cancel_key"),
		ormschema.NewTable(renderer, TraceFeedbackTable).Columns(
			physicalID(), identity("feedback_id"), tenantID(), required("trace_id", ormschema.TextKey(64)),
			required("owner", ormschema.TextKey(128)), required("owner_execution_id", ormschema.TextKey(256)),
			required("thread_id", ormschema.TextKey(256)), required("trace_status", ormschema.TextKey(32)),
			required("trace_started_at_ns", ormschema.BigInt()), required("rating", ormschema.TextKey(32)),
			required("note", ormschema.LongText()), required("created_by", ormschema.TextKey(256)),
			required("created_at_ns", ormschema.BigInt()), required("idempotency_key", ormschema.TextKey(256)),
		).PrimaryKey("id").Unique("tenant_id", "feedback_id").Unique("tenant_id", "idempotency_key"),
		ormschema.NewTable(renderer, EvaluationCaseTable).Columns(
			physicalID(), identity("evaluation_case_id"), tenantID(), required("trace_id", ormschema.TextKey(64)),
			required("owner", ormschema.TextKey(128)), required("owner_execution_id", ormschema.TextKey(256)),
			required("thread_id", ormschema.TextKey(256)), required("trace_status", ormschema.TextKey(32)),
			required("trace_started_at_ns", ormschema.BigInt()), required("status", ormschema.TextKey(32)),
			required("reason", ormschema.LongText()), required("created_by", ormschema.TextKey(256)),
			required("created_at_ns", ormschema.BigInt()), required("idempotency_key", ormschema.TextKey(256)),
		).PrimaryKey("id").Unique("tenant_id", "evaluation_case_id").Unique("tenant_id", "idempotency_key"),
	}
	for _, table := range tables {
		statement, _, err := table.Build()
		if err != nil {
			return nil, fmt.Errorf("build Monitor operator-state table: %w", err)
		}
		statements = append(statements, statement)
	}
	for _, index := range []struct {
		name, table string
		columns     []string
	}{
		{"_monitor_incidents_recent", IncidentTable, []string{"tenant_id", "updated_at_ns"}},
		{"_monitor_maintenance_recent", MaintenanceTable, []string{"tenant_id", "created_at_ns"}},
		{"_monitor_trace_feedback_recent", TraceFeedbackTable, []string{"tenant_id", "created_at_ns"}},
		{"_monitor_evaluation_cases_recent", EvaluationCaseTable, []string{"tenant_id", "created_at_ns"}},
	} {
		statement, _, err := ormschema.NewIndex(renderer, index.name, index.table).Columns(index.columns...).Build()
		if err != nil {
			return nil, fmt.Errorf("build Monitor operator-state index %s: %w", index.name, err)
		}
		statements = append(statements, statement)
	}
	return []ormmigration.Migration{{Version: SchemaVersion, Name: "monitor_operator_state", Statements: statements}}, nil
}

func physicalID() ormschema.ColumnDefinition {
	return ormschema.Column("id", ormschema.BigInt()).NotNull().AutoIncrement()
}

func identity(name string) ormschema.ColumnDefinition {
	return required(name, ormschema.TextKey(128)).ASCIIKey()
}

func tenantID() ormschema.ColumnDefinition {
	return required("tenant_id", ormschema.TextKey(256)).ASCIIKey()
}

func required(name string, kind ormschema.ColumnType) ormschema.ColumnDefinition {
	return ormschema.Column(name, kind).NotNull()
}

func optional(name string, kind ormschema.ColumnType) ormschema.ColumnDefinition {
	return ormschema.Column(name, kind)
}
