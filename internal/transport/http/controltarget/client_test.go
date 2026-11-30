package controltarget

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
	monitoringapplication "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

func TestExecuteForwardsOnlyBoundedIdentityHeadersAndValidatesReceipt(t *testing.T) {
	now := time.Now().UTC()
	command := monitoringcontract.ControlRequest{ContractVersion: monitoringcontract.ControlContractVersion, Owner: "report", Control: "report.retry", ResourceType: "report", ResourceID: "sales", Reason: "Recover snapshot"}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path != controlPath || request.Method != http.MethodPost || request.Header.Get("Authorization") != "Bearer user-token" || request.Header.Get("X-Workspace-ID") != "workspace-1" || request.Header.Get("Idempotency-Key") != "control-1" {
			t.Fatalf("request=%s %s headers=%v", request.Method, request.URL.Path, request.Header)
		}
		var received monitoringcontract.ControlRequest
		if err := json.NewDecoder(request.Body).Decode(&received); err != nil || received != command {
			t.Fatalf("received=%#v err=%v", received, err)
		}
		_ = json.NewEncoder(response).Encode(monitoringcontract.ControlReceipt{
			ContractVersion: monitoringcontract.ControlContractVersion, Owner: command.Owner, Control: command.Control, ResourceType: command.ResourceType, ResourceID: command.ResourceID,
			OperationID: "operation-1", Outcome: "succeeded", ResourceState: "succeeded", ExecutedAt: now,
			Verification: &monitoringcontract.ControlVerification{Status: monitoringcontract.ControlVerificationVerified, ResourceState: "succeeded", QueueKey: "report.snapshot_recovery", QueueState: monitoringcontract.ControlQueueConverged, ObservedAt: now},
		})
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := client.Execute(t.Context(), command, monitoringapplication.ControlCredential{Authorization: "Bearer user-token", WorkspaceID: "workspace-1"}, "control-1")
	if err != nil || receipt.OperationID != "operation-1" {
		t.Fatalf("receipt=%#v err=%v", receipt, err)
	}
}

func TestExecuteDoesNotLeakTargetErrorBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, _ *http.Request) {
		response.WriteHeader(http.StatusServiceUnavailable)
		_, _ = response.Write([]byte("secret-target-body"))
	}))
	t.Cleanup(server.Close)
	client, err := NewClient(Config{Endpoint: server.URL, HTTPClient: server.Client()})
	if err != nil {
		t.Fatal(err)
	}
	command := monitoringcontract.ControlRequest{ContractVersion: monitoringcontract.ControlContractVersion, Owner: "report", Control: "report.retry", ResourceType: "report", ResourceID: "sales", Reason: "Recover snapshot"}
	_, err = client.Execute(t.Context(), command, monitoringapplication.ControlCredential{Authorization: "Bearer user-token", WorkspaceID: "workspace-1"}, "control-1")
	if err == nil || strings.Contains(err.Error(), "secret-target-body") {
		t.Fatalf("err=%v", err)
	}
}

func TestClientRejectsExternalPlainHTTP(t *testing.T) {
	if _, err := NewClient(Config{Endpoint: "http://runtime.example.com"}); err == nil {
		t.Fatal("external plain HTTP endpoint accepted")
	}
	if _, err := NewClient(Config{Endpoint: "http://host.docker.internal:8080"}); err != nil {
		t.Fatal(err)
	}
}
