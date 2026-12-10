package schema

import "github.com/domainry/domainry-foundation/schemaownership"

func SchemaOwnership() []schemaownership.Table {
	return []schemaownership.Table{
		{
			Name: IncidentTable, Owner: MigrationOwner, Kind: schemaownership.KindState, TenantScope: schemaownership.ScopeTenant,
			RetentionClass: schemaownership.RetentionProduct, PrimaryKey: []string{"id"}, UniqueKey: []string{"tenant_id", "incident_id"},
			BoundedQueryPath: "tenant plus incident identity point lookup; tenant recent snapshot is limited",
			DeletionPolicy:   "delete with the owning tenant after the configured operator-history retention period",
		},
		{
			Name: IncidentNoteTable, Owner: MigrationOwner, Kind: schemaownership.KindDependent, TenantScope: schemaownership.ScopeTenant,
			RetentionClass: schemaownership.RetentionProduct, PrimaryKey: []string{"id"}, UniqueKey: []string{"tenant_id", "note_id"},
			BoundedQueryPath: "tenant plus incident identity ordered note lookup",
			DeletionPolicy:   "delete with the parent incident and owning tenant retention policy",
		},
		{
			Name: MaintenanceTable, Owner: MigrationOwner, Kind: schemaownership.KindState, TenantScope: schemaownership.ScopeTenant,
			RetentionClass: schemaownership.RetentionProduct, PrimaryKey: []string{"id"}, UniqueKey: []string{"tenant_id", "maintenance_id"},
			BoundedQueryPath: "tenant plus maintenance identity point lookup; tenant recent snapshot is limited",
			DeletionPolicy:   "delete with the owning tenant after the configured operator-history retention period",
		},
		{
			Name: TraceFeedbackTable, Owner: MigrationOwner, Kind: schemaownership.KindState, TenantScope: schemaownership.ScopeTenant,
			RetentionClass: schemaownership.RetentionProduct, PrimaryKey: []string{"id"}, UniqueKey: []string{"tenant_id", "feedback_id"},
			BoundedQueryPath: "tenant recent feedback query is limited and ordered by creation time",
			DeletionPolicy:   "delete with the owning tenant after the configured evaluation retention period",
		},
		{
			Name: EvaluationCaseTable, Owner: MigrationOwner, Kind: schemaownership.KindState, TenantScope: schemaownership.ScopeTenant,
			RetentionClass: schemaownership.RetentionProduct, PrimaryKey: []string{"id"}, UniqueKey: []string{"tenant_id", "evaluation_case_id"},
			BoundedQueryPath: "tenant recent evaluation-case query is limited and ordered by creation time",
			DeletionPolicy:   "delete with the owning tenant after the configured evaluation retention period",
		},
	}
}

func OwnedTables() []string { return schemaownership.Names(SchemaOwnership()) }
