package saas

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	monitoring "github.com/domainry/domainry-monitoring/internal/application/monitoring"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/persistence/operatorstate"
	_ "modernc.org/sqlite"
)

type operatorAlertReader struct{ alert monitoring.AlertView }

func (reader operatorAlertReader) Active(context.Context) ([]monitoring.AlertView, error) {
	return []monitoring.AlertView{reader.alert}, nil
}

type operatorSilencer struct {
	ensured int
	deleted int
}

func (silencer *operatorSilencer) Ensure(context.Context, monitoring.MaintenanceWindow) (string, error) {
	silencer.ensured++
	return "silence-1", nil
}

func (silencer *operatorSilencer) Delete(context.Context, string) error {
	silencer.deleted++
	return nil
}

func testOperatorService(t *testing.T, now time.Time) (*monitoring.OperatorService, *operatorSilencer, monitoring.AlertView) {
	t.Helper()
	database, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "monitor.db")+"?_pragma=foreign_keys(ON)")
	if err != nil {
		t.Fatal(err)
	}
	database.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = database.Close() })
	repository, err := operatorstate.New(database)
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.Initialize(t.Context()); err != nil {
		t.Fatal(err)
	}
	alert := monitoring.AlertView{Fingerprint: "0123456789abcdef", Name: "DomainryQueueStalled", Owner: "report", Service: "domainry-runtime", State: monitoring.AlertStateFiring, StartedAt: now.Add(-time.Hour)}
	silencer := &operatorSilencer{}
	service, err := monitoring.NewOperatorService(repository, operatorAlertReader{alert: alert}, silencer, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	return service, silencer, alert
}

func TestOperatorRoutesRequireExactPermissionAndPersistVerifiedIdentity(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	operators, silencer, alert := testOperatorService(t, now)
	handler, err := New(Options{Queries: productQueries(t), Operators: operators, ProductGuard: testProductGuard(map[string]bool{
		monitoring.PermissionAlertRead: true, monitoring.PermissionAlertManage: true,
	})})
	if err != nil {
		t.Fatal(err)
	}
	identity := `{"fingerprint":"` + alert.Fingerprint + `","alert_name":"` + alert.Name + `","owner":"` + alert.Owner + `","service":"` + alert.Service + `","started_at":"` + alert.StartedAt.Format(time.RFC3339Nano) + `"}`
	request := httptest.NewRequest(http.MethodPost, "/api/monitoring/v2/incidents/acknowledgements", bytes.NewBufferString(`{"identity":`+identity+`,"note":"Investigating"}`))
	request.Header.Set("Authorization", "Bearer user-session")
	request.Header.Set("Idempotency-Key", "acknowledge-incident-1")
	response := httptest.NewRecorder()
	handler.Routes().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"acknowledged_by":"user-1"`) {
		t.Fatalf("ack status=%d body=%s", response.Code, response.Body.String())
	}
	maintenance := `{"scope":{"owner":"report","service":"domainry-runtime","alert_name":"DomainryQueueStalled"},"starts_at":"2026-11-30T12:00:00Z","ends_at":"2026-11-30T14:00:00Z","reason":"Drain queue"}`
	request = httptest.NewRequest(http.MethodPost, "/api/monitoring/v2/maintenance-windows", bytes.NewBufferString(maintenance))
	request.Header.Set("Authorization", "Bearer user-session")
	request.Header.Set("Idempotency-Key", "maintenance-create-1")
	response = httptest.NewRecorder()
	handler.Routes().ServeHTTP(response, request)
	if response.Code != http.StatusOK || silencer.ensured != 1 || !strings.Contains(response.Body.String(), `"silence_id":"silence-1"`) {
		t.Fatalf("maintenance status=%d calls=%d body=%s", response.Code, silencer.ensured, response.Body.String())
	}
	var created monitoring.MaintenanceWindow
	if err = json.Unmarshal(response.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodDelete, "/api/monitoring/v2/maintenance-windows/"+created.ID, nil)
	request.Header.Set("Authorization", "Bearer user-session")
	request.Header.Set("Idempotency-Key", "maintenance-cancel-1")
	response = httptest.NewRecorder()
	handler.Routes().ServeHTTP(response, request)
	if response.Code != http.StatusOK || silencer.deleted != 1 || !strings.Contains(response.Body.String(), `"status":"cancelled"`) {
		t.Fatalf("cancel status=%d calls=%d body=%s", response.Code, silencer.deleted, response.Body.String())
	}
	request = httptest.NewRequest(http.MethodGet, "/api/monitoring/v2/alerts", nil)
	request.Header.Set("Authorization", "Bearer user-session")
	response = httptest.NewRecorder()
	handler.Routes().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"management_enabled":true`) || !strings.Contains(response.Body.String(), `"acknowledged":true`) {
		t.Fatalf("alerts status=%d body=%s", response.Code, response.Body.String())
	}

	denied, err := New(Options{Queries: productQueries(t), Operators: operators, ProductGuard: testProductGuard(map[string]bool{monitoring.PermissionAlertRead: true})})
	if err != nil {
		t.Fatal(err)
	}
	request = httptest.NewRequest(http.MethodPost, "/api/monitoring/v2/incidents/notes", bytes.NewBufferString(`{"identity":`+identity+`,"body":"detail"}`))
	request.Header.Set("Authorization", "Bearer user-session")
	request.Header.Set("Idempotency-Key", "incident-note-1")
	response = httptest.NewRecorder()
	denied.Routes().ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("denied status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestOperatorStateCannotBeEnabledInLocalReadOnlyMode(t *testing.T) {
	operators, _, _ := testOperatorService(t, time.Now().UTC())
	if _, err := New(Options{Queries: productQueries(t), Operators: operators, AllowUnauthenticatedRead: true}); err == nil {
		t.Fatal("unauthenticated local mode accepted operator state")
	}
}
