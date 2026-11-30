package controltarget_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
	monitoringapplication "github.com/domainry/domainry-monitoring/internal/application/monitoring"
	"github.com/domainry/domainry-monitoring/internal/infrastructure/observability/alertmanager"
	"github.com/domainry/domainry-monitoring/internal/transport/http/controltarget"
)

// TestLiveRecoveryControlClosedLoop is an opt-in acceptance test. It uses one
// already-running Runtime and Alertmanager; it never starts another service.
// Credentials are supplied only through the environment and are not logged.
func TestLiveRecoveryControlClosedLoop(t *testing.T) {
	runtimeOrigin := strings.TrimSpace(os.Getenv("DOMAINRY_LIVE_CONTROL_ORIGIN"))
	alertmanagerOrigin := strings.TrimSpace(os.Getenv("DOMAINRY_LIVE_ALERTMANAGER_ORIGIN"))
	accessToken := strings.TrimSpace(os.Getenv("DOMAINRY_LIVE_CONTROL_ACCESS_TOKEN"))
	workspaceID := strings.TrimSpace(os.Getenv("DOMAINRY_LIVE_CONTROL_WORKSPACE_ID"))
	if runtimeOrigin == "" || alertmanagerOrigin == "" || accessToken == "" || workspaceID == "" {
		t.Skip("live recovery control environment is not configured")
	}

	now := time.Now().UTC().Truncate(time.Second)
	alertName := "DomainryRecoveryControlAcceptance"
	labels := map[string]string{
		"alertname": alertName, "owner": "report", "service_name": "crm-runtime", "severity": "warning",
	}
	postLiveAlert(t, alertmanagerOrigin, labels, now.Add(-time.Minute), now.Add(10*time.Minute))
	t.Cleanup(func() { postLiveAlert(t, alertmanagerOrigin, labels, now.Add(-time.Minute), time.Now().UTC()) })

	alertClient, err := alertmanager.NewClient(alertmanager.Config{Endpoint: alertmanagerOrigin})
	if err != nil {
		t.Fatal(err)
	}
	active := waitForLiveAlert(t, alertClient, alertName, true)
	target, err := controltarget.NewClient(controltarget.Config{Endpoint: runtimeOrigin})
	if err != nil {
		t.Fatal(err)
	}
	service, err := monitoringapplication.NewControlService(target, alertClient, []byte("domainry-live-control-proof-key-32-bytes"), nil)
	if err != nil {
		t.Fatal(err)
	}
	request := monitoringcontract.ControlRequest{
		ContractVersion: monitoringcontract.ControlContractVersion,
		Owner:           "report", Control: "report.retry", ResourceType: "report", ResourceID: "crm_customer_count",
		Reason: "Verify Monitor recovery closed loop", Reference: "P3-MON-003",
	}
	command := monitoringapplication.RecoveryControlCommand{
		Request: request,
		Credential: monitoringapplication.ControlCredential{
			Authorization: "Bearer " + accessToken, WorkspaceID: workspaceID,
		},
		IdempotencyKey: fmt.Sprintf("monitor-live-%d", now.UnixNano()), AlertFingerprint: active.Fingerprint,
	}
	first, err := service.Execute(t.Context(), command)
	if err != nil {
		t.Fatal(err)
	}
	if first.Verification.Status != monitoringapplication.RecoveryControlPending || first.Verification.Source.Status != monitoringcontract.ControlVerificationVerified || first.Verification.Source.QueueState != monitoringcontract.ControlQueueConverged || first.Verification.Alert.State != monitoringapplication.AlertStateFiring || first.VerificationProof == "" {
		t.Fatalf("first recovery evidence did not stay pending: %#v", first.Verification)
	}

	postLiveAlert(t, alertmanagerOrigin, labels, now.Add(-time.Minute), time.Now().UTC())
	waitForLiveAlert(t, alertClient, alertName, false)
	command.VerificationProof = first.VerificationProof
	second, err := service.Execute(t.Context(), command)
	if err != nil {
		t.Fatal(err)
	}
	if second.Verification.Status != monitoringapplication.RecoveryControlVerified || second.Verification.Alert.State != monitoringapplication.AlertStateResolved || !second.Control.Replayed || second.Control.OperationID != first.Control.OperationID {
		t.Fatalf("second recovery evidence did not verify closure: %#v", second)
	}
}

func postLiveAlert(t *testing.T, origin string, labels map[string]string, startsAt, endsAt time.Time) {
	t.Helper()
	payload, err := json.Marshal([]map[string]any{{
		"labels": labels,
		"annotations": map[string]string{
			"summary": "Recovery control acceptance alert",
		},
		"startsAt": startsAt.Format(time.RFC3339Nano), "endsAt": endsAt.Format(time.RFC3339Nano),
		"generatorURL": "http://127.0.0.1/domainry-monitoring-acceptance",
	}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(origin, "/")+"/api/v2/alerts", bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		t.Fatalf("post live alert status=%d", response.StatusCode)
	}
}

func waitForLiveAlert(t *testing.T, reader monitoringapplication.AlertReader, name string, present bool) monitoringapplication.AlertView {
	t.Helper()
	deadline := time.Now().Add(8 * time.Second)
	for {
		alerts, err := reader.Active(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, alert := range alerts {
			if alert.Name == name {
				if present {
					return alert
				}
				break
			}
		}
		if !present {
			found := false
			for _, alert := range alerts {
				found = found || alert.Name == name
			}
			if !found {
				return monitoringapplication.AlertView{}
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("live alert %q present=%t did not converge", name, present)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
