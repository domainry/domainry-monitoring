package monitoring

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
)

type recoveryControlTargetStub struct {
	calls    int
	receipts []monitoringcontract.ControlReceipt
}

func (target *recoveryControlTargetStub) Execute(_ context.Context, _ monitoringcontract.ControlRequest, _ ControlCredential, _ string) (monitoringcontract.ControlReceipt, error) {
	target.calls++
	if len(target.receipts) == 0 {
		return monitoringcontract.ControlReceipt{}, errors.New("missing receipt")
	}
	index := target.calls - 1
	if index >= len(target.receipts) {
		index = len(target.receipts) - 1
	}
	return target.receipts[index], nil
}

type recoveryAlertReaderStub struct {
	calls   int
	results [][]AlertView
	errors  []error
}

func (reader *recoveryAlertReaderStub) Active(context.Context) ([]AlertView, error) {
	reader.calls++
	index := reader.calls - 1
	if index < len(reader.errors) && reader.errors[index] != nil {
		return nil, reader.errors[index]
	}
	if index >= len(reader.results) {
		index = len(reader.results) - 1
	}
	return reader.results[index], nil
}

func TestControlServiceKeepsRecoveryPendingWhenAlertBackendFailsAfterMutation(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	request := monitoringcontract.ControlRequest{ContractVersion: monitoringcontract.ControlContractVersion, Owner: "report", Control: "report.retry", ResourceType: "report", ResourceID: "sales", Reason: "Recover snapshot"}
	receipt := monitoringcontract.ControlReceipt{
		ContractVersion: monitoringcontract.ControlContractVersion, Owner: request.Owner, Control: request.Control, ResourceType: request.ResourceType, ResourceID: request.ResourceID,
		OperationID: "operation-1", Outcome: "succeeded", ResourceState: "succeeded", ExecutedAt: now,
		Verification: &monitoringcontract.ControlVerification{Status: monitoringcontract.ControlVerificationVerified, ResourceState: "succeeded", QueueKey: "report.snapshot_recovery", QueueState: monitoringcontract.ControlQueueConverged, ObservedAt: now},
	}
	active := AlertView{Fingerprint: "0123456789abcdef", Name: "DomainryReportSnapshotFailed", Owner: "report", State: AlertStateFiring, StartedAt: now.Add(-time.Minute)}
	target := &recoveryControlTargetStub{receipts: []monitoringcontract.ControlReceipt{receipt}}
	alerts := &recoveryAlertReaderStub{results: [][]AlertView{{active}, nil}, errors: []error{nil, errors.New("alertmanager unavailable")}}
	service, err := NewControlService(target, alerts, []byte(strings.Repeat("k", 32)), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	result, err := service.Execute(t.Context(), RecoveryControlCommand{Request: request, Credential: ControlCredential{Authorization: "Bearer user-token", WorkspaceID: "workspace-1"}, IdempotencyKey: "control-1", AlertFingerprint: active.Fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	if result.Verification.Status != RecoveryControlPending || result.Verification.Alert.State != AlertStateUnknown || result.Verification.Alert.Availability != SignalUnknown || result.VerificationProof == "" || target.calls != 1 {
		t.Fatalf("result=%#v calls=%d", result, target.calls)
	}
}

func TestControlServiceFailsOverallWhenSourceFailsOrQueueDoesNotConverge(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	request := monitoringcontract.ControlRequest{ContractVersion: monitoringcontract.ControlContractVersion, Owner: "agent", Control: "agent.retry", ResourceType: "task", ResourceID: "task-1", Reason: "Retry task"}
	active := AlertView{Fingerprint: "0123456789abcdef", Name: "DomainryAgentTaskQueueStalled", Owner: "agent", State: AlertStateFiring, StartedAt: now.Add(-time.Minute)}
	tests := []struct {
		name         string
		verification monitoringcontract.ControlVerification
	}{
		{name: "source failed", verification: monitoringcontract.ControlVerification{Status: monitoringcontract.ControlVerificationFailed, ResourceState: "failed", QueueKey: "agent.task", QueueState: monitoringcontract.ControlQueueConverged, ObservedAt: now}},
		{name: "queue not converging", verification: monitoringcontract.ControlVerification{Status: monitoringcontract.ControlVerificationFailed, ResourceState: "retry_scheduled", QueueKey: "agent.task", QueueState: monitoringcontract.ControlQueueNotConverging, ObservedAt: now}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			target := &recoveryControlTargetStub{receipts: []monitoringcontract.ControlReceipt{{
				ContractVersion: monitoringcontract.ControlContractVersion, Owner: request.Owner, Control: request.Control, ResourceType: request.ResourceType, ResourceID: request.ResourceID,
				OperationID: "operation-1", Outcome: "succeeded", ResourceState: test.verification.ResourceState, ExecutedAt: now, Verification: &test.verification,
			}}}
			alerts := &recoveryAlertReaderStub{results: [][]AlertView{{active}, {}}}
			service, err := NewControlService(target, alerts, []byte(strings.Repeat("k", 32)), func() time.Time { return now })
			if err != nil {
				t.Fatal(err)
			}
			result, err := service.Execute(t.Context(), RecoveryControlCommand{Request: request, Credential: ControlCredential{Authorization: "Bearer user-token", WorkspaceID: "workspace-1"}, IdempotencyKey: "control-1", AlertFingerprint: active.Fingerprint})
			if err != nil || result.Verification.Status != RecoveryControlFailed || result.Verification.Alert.State != AlertStateResolved {
				t.Fatalf("result=%#v err=%v", result, err)
			}
		})
	}
}

func TestControlServiceRequiresActiveAlertThenVerifiesResolvedReplay(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	request := monitoringcontract.ControlRequest{ContractVersion: monitoringcontract.ControlContractVersion, Owner: "report", Control: "report.retry", ResourceType: "report", ResourceID: "sales", Reason: "Recover snapshot"}
	credential := ControlCredential{Authorization: "Bearer user-token", WorkspaceID: "workspace-1"}
	fingerprint := "0123456789abcdef"
	active := AlertView{Fingerprint: fingerprint, Name: "DomainryReportSnapshotFailed", Owner: "report", State: AlertStateFiring, StartedAt: now.Add(-time.Minute)}
	pending := monitoringcontract.ControlReceipt{
		ContractVersion: monitoringcontract.ControlContractVersion, Owner: request.Owner, Control: request.Control, ResourceType: request.ResourceType, ResourceID: request.ResourceID,
		OperationID: "operation-1", Outcome: "succeeded", ResourceState: "refreshing", ExecutedAt: now,
		Verification: &monitoringcontract.ControlVerification{Status: monitoringcontract.ControlVerificationPending, ResourceState: "refreshing", QueueKey: "report.snapshot_recovery", QueueState: monitoringcontract.ControlQueuePending, ObservedAt: now},
	}
	verified := pending
	verified.Replayed = true
	verified.ResourceState = "succeeded"
	verified.Verification = &monitoringcontract.ControlVerification{Status: monitoringcontract.ControlVerificationVerified, ResourceState: "succeeded", QueueKey: "report.snapshot_recovery", QueueState: monitoringcontract.ControlQueueConverged, ObservedAt: now.Add(time.Minute)}
	target := &recoveryControlTargetStub{receipts: []monitoringcontract.ControlReceipt{pending, verified}}
	alerts := &recoveryAlertReaderStub{results: [][]AlertView{{active}, {active}, {}}}
	service, err := NewControlService(target, alerts, []byte(strings.Repeat("k", 32)), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.Execute(t.Context(), RecoveryControlCommand{Request: request, Credential: credential, IdempotencyKey: "control-1", AlertFingerprint: fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	if first.Verification.Status != RecoveryControlPending || first.Verification.Alert.State != AlertStateFiring || first.VerificationProof == "" || target.calls != 1 {
		t.Fatalf("first=%#v calls=%d", first, target.calls)
	}
	second, err := service.Execute(t.Context(), RecoveryControlCommand{Request: request, Credential: credential, IdempotencyKey: "control-1", AlertFingerprint: fingerprint, VerificationProof: first.VerificationProof})
	if err != nil {
		t.Fatal(err)
	}
	if second.Verification.Status != RecoveryControlVerified || second.Verification.Alert.State != AlertStateResolved || second.Verification.Alert.Availability != SignalAvailable || second.VerificationProof != first.VerificationProof || target.calls != 2 {
		t.Fatalf("second=%#v calls=%d", second, target.calls)
	}
}

func TestControlServiceDoesNotExecuteWithoutActiveAlert(t *testing.T) {
	now := time.Now().UTC()
	target := &recoveryControlTargetStub{}
	alerts := &recoveryAlertReaderStub{results: [][]AlertView{{}}}
	service, err := NewControlService(target, alerts, []byte(strings.Repeat("k", 32)), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	request := monitoringcontract.ControlRequest{ContractVersion: monitoringcontract.ControlContractVersion, Owner: "report", Control: "report.retry", ResourceType: "report", ResourceID: "sales", Reason: "Recover snapshot"}
	_, err = service.Execute(t.Context(), RecoveryControlCommand{Request: request, Credential: ControlCredential{Authorization: "Bearer user-token", WorkspaceID: "workspace-1"}, IdempotencyKey: "control-1", AlertFingerprint: "0123456789abcdef"})
	if RecoveryControlErrorCodeOf(err) != RecoveryControlErrorAlertNotActive || target.calls != 0 {
		t.Fatalf("err=%v calls=%d", err, target.calls)
	}
}

func TestControlServiceDoesNotExecuteForFingerprintOwnedByAnotherOwner(t *testing.T) {
	now := time.Now().UTC()
	target := &recoveryControlTargetStub{}
	alerts := &recoveryAlertReaderStub{results: [][]AlertView{{{Fingerprint: "0123456789abcdef", Name: "DomainryAgentTaskQueueStalled", Owner: "agent", State: AlertStateFiring, StartedAt: now.Add(-time.Minute)}}}}
	service, err := NewControlService(target, alerts, []byte(strings.Repeat("k", 32)), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	request := monitoringcontract.ControlRequest{ContractVersion: monitoringcontract.ControlContractVersion, Owner: "report", Control: "report.retry", ResourceType: "report", ResourceID: "sales", Reason: "Recover snapshot"}
	_, err = service.Execute(t.Context(), RecoveryControlCommand{Request: request, Credential: ControlCredential{Authorization: "Bearer user-token", WorkspaceID: "workspace-1"}, IdempotencyKey: "control-1", AlertFingerprint: "0123456789abcdef"})
	if RecoveryControlErrorCodeOf(err) != RecoveryControlErrorAlertNotActive || target.calls != 0 {
		t.Fatalf("err=%v calls=%d", err, target.calls)
	}
}

func TestControlServiceRejectsProofReplayAcrossWorkspaceOrRequest(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	request := monitoringcontract.ControlRequest{ContractVersion: monitoringcontract.ControlContractVersion, Owner: "report", Control: "report.retry", ResourceType: "report", ResourceID: "sales", Reason: "Recover snapshot"}
	receipt := monitoringcontract.ControlReceipt{
		ContractVersion: monitoringcontract.ControlContractVersion, Owner: request.Owner, Control: request.Control, ResourceType: request.ResourceType, ResourceID: request.ResourceID,
		OperationID: "operation-1", Outcome: "succeeded", ResourceState: "refreshing", ExecutedAt: now,
		Verification: &monitoringcontract.ControlVerification{Status: monitoringcontract.ControlVerificationPending, ResourceState: "refreshing", QueueKey: "report.snapshot_recovery", QueueState: monitoringcontract.ControlQueuePending, ObservedAt: now},
	}
	target := &recoveryControlTargetStub{receipts: []monitoringcontract.ControlReceipt{receipt}}
	active := AlertView{Fingerprint: "0123456789abcdef", Name: "DomainryReportSnapshotFailed", Owner: "report", State: AlertStateFiring, StartedAt: now.Add(-time.Minute)}
	alerts := &recoveryAlertReaderStub{results: [][]AlertView{{active}, {active}}}
	service, err := NewControlService(target, alerts, []byte(strings.Repeat("k", 32)), func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.Execute(t.Context(), RecoveryControlCommand{Request: request, Credential: ControlCredential{Authorization: "Bearer user-token", WorkspaceID: "workspace-1"}, IdempotencyKey: "control-1", AlertFingerprint: active.Fingerprint})
	if err != nil {
		t.Fatal(err)
	}
	_, err = service.Execute(t.Context(), RecoveryControlCommand{Request: request, Credential: ControlCredential{Authorization: "Bearer user-token", WorkspaceID: "workspace-2"}, IdempotencyKey: "control-1", AlertFingerprint: active.Fingerprint, VerificationProof: first.VerificationProof})
	if RecoveryControlErrorCodeOf(err) != RecoveryControlErrorInvalid || target.calls != 1 {
		t.Fatalf("err=%v calls=%d", err, target.calls)
	}
}

func TestControlServiceRejectsTamperedOrExpiredProof(t *testing.T) {
	now := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	clock := now
	request := monitoringcontract.ControlRequest{ContractVersion: monitoringcontract.ControlContractVersion, Owner: "report", Control: "report.retry", ResourceType: "report", ResourceID: "sales", Reason: "Recover snapshot"}
	receipt := monitoringcontract.ControlReceipt{
		ContractVersion: monitoringcontract.ControlContractVersion, Owner: request.Owner, Control: request.Control, ResourceType: request.ResourceType, ResourceID: request.ResourceID,
		OperationID: "operation-1", Outcome: "succeeded", ResourceState: "refreshing", ExecutedAt: now,
		Verification: &monitoringcontract.ControlVerification{Status: monitoringcontract.ControlVerificationPending, ResourceState: "refreshing", QueueKey: "report.snapshot_recovery", QueueState: monitoringcontract.ControlQueuePending, ObservedAt: now},
	}
	target := &recoveryControlTargetStub{receipts: []monitoringcontract.ControlReceipt{receipt}}
	active := AlertView{Fingerprint: "0123456789abcdef", Name: "DomainryReportSnapshotFailed", Owner: "report", State: AlertStateFiring, StartedAt: now.Add(-time.Minute)}
	alerts := &recoveryAlertReaderStub{results: [][]AlertView{{active}, {active}}}
	service, err := NewControlService(target, alerts, []byte(strings.Repeat("k", 32)), func() time.Time { return clock })
	if err != nil {
		t.Fatal(err)
	}
	command := RecoveryControlCommand{Request: request, Credential: ControlCredential{Authorization: "Bearer user-token", WorkspaceID: "workspace-1"}, IdempotencyKey: "control-1", AlertFingerprint: active.Fingerprint}
	first, err := service.Execute(t.Context(), command)
	if err != nil {
		t.Fatal(err)
	}
	replacement := byte('x')
	if first.VerificationProof[0] == replacement {
		replacement = 'y'
	}
	command.VerificationProof = string(replacement) + first.VerificationProof[1:]
	_, err = service.Execute(t.Context(), command)
	if RecoveryControlErrorCodeOf(err) != RecoveryControlErrorInvalid || target.calls != 1 {
		t.Fatalf("tampered err=%v calls=%d", err, target.calls)
	}
	clock = now.Add(25 * time.Hour)
	command.VerificationProof = first.VerificationProof
	_, err = service.Execute(t.Context(), command)
	if RecoveryControlErrorCodeOf(err) != RecoveryControlErrorInvalid || target.calls != 1 {
		t.Fatalf("expired err=%v calls=%d", err, target.calls)
	}
}
