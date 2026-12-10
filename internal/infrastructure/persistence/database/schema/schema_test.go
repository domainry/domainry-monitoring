package schema_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/domainry/domainry-foundation/schemaownership"
	monitoringpersistence "github.com/domainry/domainry-monitoring/internal/infrastructure/persistence"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/database/schema"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/driver"
)

func TestOperatorStateSchemaIsOwnedAndPortable(t *testing.T) {
	ownership := schema.SchemaOwnership()
	if err := schemaownership.ValidateAll(ownership); err != nil {
		t.Fatal(err)
	}
	if got, want := schema.OwnedTables(), []string{
		schema.IncidentTable,
		schema.IncidentNoteTable,
		schema.MaintenanceTable,
		schema.TraceFeedbackTable,
		schema.EvaluationCaseTable,
	}; !slices.Equal(got, want) {
		t.Fatalf("owned tables=%v want=%v", got, want)
	}
	for _, name := range []driver.Name{driver.SQLite, driver.Postgres, driver.MySQL} {
		t.Run(string(name), func(t *testing.T) {
			renderer, err := monitoringpersistence.Renderer(name, "")
			if err != nil {
				t.Fatal(err)
			}
			migrations, err := schema.Migrations(renderer)
			if err != nil {
				t.Fatal(err)
			}
			if len(migrations) != 1 || migrations[0].Version != schema.SchemaVersion || len(migrations[0].Statements) != 9 {
				t.Fatalf("migrations=%#v", migrations)
			}
			joined := strings.Join(migrations[0].Statements, "\n")
			for _, table := range schema.OwnedTables() {
				if !strings.Contains(joined, "CREATE TABLE "+renderer.Table(table)) {
					t.Errorf("schema is missing table %s: %s", table, joined)
				}
			}
			if name == driver.MySQL && strings.Contains(strings.ToUpper(joined), "TEXT NOT NULL DEFAULT") {
				t.Fatalf("MySQL schema contains a non-portable TEXT default: %s", joined)
			}
		})
	}
}
