package operatorstate_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/alertmanager"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/database/operatorstate"
	monitoringsqlite "github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/sqlite"
	_ "modernc.org/sqlite"
)

type liveAlertReader struct{}

func (liveAlertReader) Active(context.Context) ([]monitoring.AlertView, error) { return nil, nil }

func TestLiveAlertmanagerMaintenanceLifecycle(t *testing.T) {
	origin := strings.TrimRight(strings.TrimSpace(os.Getenv("DOMAINRY_MONITORING_LIVE_ALERTMANAGER_ORIGIN")), "/")
	if origin == "" {
		t.Skip("DOMAINRY_MONITORING_LIVE_ALERTMANAGER_ORIGIN is not configured")
	}
	database, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "monitor.db")+"?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	defer database.Close()
	repository, err := operatorstate.New(database, monitoringsqlite.NewEngine().Renderer(""))
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	client, err := alertmanager.NewClient(alertmanager.Config{Endpoint: origin})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	service, err := monitoring.NewOperatorService(repository, liveAlertReader{}, client, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	principal := monitoring.OperatorPrincipal{TenantID: "monitor-live-tenant", SubjectID: "monitor-live-operator"}
	window, err := service.CreateMaintenance(t.Context(), monitoring.MaintenanceCreateCommand{
		Scope:    monitoring.MaintenanceScope{Owner: "monitor-live", Service: "domainry-monitoring", AlertName: "DomainryMonitorMaintenanceAcceptance"},
		StartsAt: now, EndsAt: now.Add(5 * time.Minute), Reason: "P3-MON-004 live acceptance", Principal: principal, IdempotencyKey: "monitor-live-maintenance-create",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Delete(context.Background(), window.SilenceID) })
	if window.SilenceID == "" || window.Status != monitoring.MaintenanceActive {
		t.Fatalf("created window=%#v", window)
	}
	state := liveSilenceState(t, origin, window.SilenceID)
	if state != "active" && state != "pending" {
		t.Fatalf("created silence state=%q", state)
	}
	cancelled, err := service.CancelMaintenance(t.Context(), monitoring.MaintenanceCancelCommand{ID: window.ID, Principal: principal, IdempotencyKey: "monitor-live-maintenance-cancel"})
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != monitoring.MaintenanceCancelled || cancelled.CancelledAt.IsZero() {
		t.Fatalf("cancelled window=%#v", cancelled)
	}
	state = liveSilenceState(t, origin, window.SilenceID)
	if state == "active" || state == "pending" {
		t.Fatalf("cancelled silence remains %q", state)
	}
}

func liveSilenceState(t *testing.T, origin, id string) string {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, origin+"/api/v2/silences", nil)
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("silence query status=%d", response.StatusCode)
	}
	var silences []struct {
		ID     string `json:"id"`
		Status struct {
			State string `json:"state"`
		} `json:"status"`
	}
	if err = json.NewDecoder(response.Body).Decode(&silences); err != nil {
		t.Fatal(err)
	}
	for _, silence := range silences {
		if silence.ID == id {
			return silence.Status.State
		}
	}
	return "absent"
}
