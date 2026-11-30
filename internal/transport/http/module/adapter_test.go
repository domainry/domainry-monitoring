package module

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/domainry/domainry-foundation/modulehttp"
	identitysdk "github.com/domainry/domainry-identity-sdk"
	monitoringsdk "github.com/domainry/domainry-monitoring-sdk"
	"github.com/domainry/domainry-monitoring-sdk/contract"
)

func TestSurfaceUsesMonitoringSDKHTTPContract(t *testing.T) {
	contract := monitoringsdk.MonitoringHTTPAdapterContract()
	routes, err := monitoringRoutes()
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	for _, route := range routes {
		mux.HandleFunc(route.Pattern(), func(http.ResponseWriter, *http.Request) {})
	}
	adapter := &adapter{mux: mux, routes: routes}
	if adapter.Owner() != contract.Owner || adapter.Name() != contract.Name {
		t.Fatalf("adapter identity=%s/%s contract=%s/%s", adapter.Owner(), adapter.Name(), contract.Owner, contract.Name)
	}
	routes = adapter.Routes()
	if len(routes) != 3 || routes[0].Pattern() != contract.Routes[0].Pattern() || routes[1].Pattern() != contract.Routes[1].Pattern() || routes[2].Pattern() != contract.Routes[2].Pattern() || routes[0].Action.Permission == nil || routes[0].Action.Permission.Key != monitoringsdk.ActionMonitoringSnapshotRead || routes[1].Action.Permission == nil || routes[1].Action.Permission.Key != monitoringsdk.ActionMonitoringTraceDetailRead || routes[2].Action.Permission == nil || routes[2].Action.Permission.Key != monitoringsdk.ActionMonitoringControlExecute {
		t.Fatalf("adapter routes=%#v", routes)
	}
	if err := modulehttp.ValidateAdapter(adapter); err != nil {
		t.Fatal(err)
	}
}

type snapshotBindingStub struct {
	monitoringsdk.Binding
	calls        int
	detailCalls  int
	detailErr    error
	controlCalls int
	controlErr   error
	snapshot     contract.ObservationEnvelope
}

func (binding *snapshotBindingStub) Snapshot(context.Context) (contract.ObservationEnvelope, error) {
	binding.calls++
	if binding.snapshot.ContractVersion != "" {
		return binding.snapshot, nil
	}
	return contract.ObservationEnvelope{ContractVersion: contract.Version}, nil
}

func (binding *snapshotBindingStub) ResolveTraceDetail(_ context.Context, request contract.TraceDetailRequest, _ contract.TraceDetailPrincipal) (contract.TraceDetail, error) {
	binding.detailCalls++
	if binding.detailErr != nil {
		return contract.TraceDetail{}, binding.detailErr
	}
	content := json.RawMessage(`"Owner-redacted content"`)
	digest := sha256.Sum256(content)
	return contract.TraceDetail{
		ContractVersion: contract.TraceDetailContractVersion, Owner: request.Owner, OwnerExecutionID: request.OwnerExecutionID,
		ContentReference: request.ContentReference, SpanKind: request.SpanKind, Title: "Agent model", Redacted: true, RetrievedAt: time.Now().UTC(),
		Sections: []contract.TraceDetailSection{{Key: "input", Label: "Input", MediaType: contract.TraceDetailMediaTypeText, Content: content, PayloadSHA256: hex.EncodeToString(digest[:]), OriginalBytes: int64(len(content))}},
	}, nil
}

func (binding *snapshotBindingStub) ExecuteControl(_ context.Context, request contract.ControlRequest, _ contract.ControlPrincipal, _ string) (contract.ControlReceipt, error) {
	binding.controlCalls++
	if binding.controlErr != nil {
		return contract.ControlReceipt{}, binding.controlErr
	}
	return contract.ControlReceipt{
		ContractVersion: contract.ControlContractVersion, Owner: request.Owner, Control: request.Control,
		ResourceType: request.ResourceType, ResourceID: request.ResourceID, OperationID: "operation-1",
		Outcome: "succeeded", ResourceState: "succeeded", ExecutedAt: time.Now().UTC(),
		Verification: &contract.ControlVerification{Status: contract.ControlVerificationVerified, ResourceState: "succeeded", QueueKey: "report.snapshot_recovery", QueueState: contract.ControlQueueConverged, ObservedAt: time.Now().UTC()},
	}, nil
}

func TestSurfaceEnforcesUnrestrictedSnapshotScopeAtOwningHandler(t *testing.T) {
	binding := &snapshotBindingStub{}
	adapter, err := NewAdapter(binding)
	if err != nil {
		t.Fatal(err)
	}

	unauthenticated := httptest.NewRecorder()
	adapter.Handler().ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodGet, "/monitoring/v2/snapshot", nil))
	if unauthenticated.Code != http.StatusUnauthorized || binding.calls != 0 {
		t.Fatalf("unauthenticated status=%d calls=%d", unauthenticated.Code, binding.calls)
	}

	now := time.Now().UTC()
	for _, test := range []struct {
		name  string
		scope identitysdk.DataScope
		want  int
	}{
		{name: "all", scope: identitysdk.DataScopeAll, want: http.StatusOK},
		{name: "owner", scope: identitysdk.DataScopeOwner, want: http.StatusForbidden},
	} {
		t.Run(test.name, func(t *testing.T) {
			principal := metricsPrincipal(now, monitoringsdk.ActionMonitoringSnapshotRead, monitoringsdk.ActionMonitoringSnapshotRead, test.scope)
			ctx := identitysdk.WithRequestIdentity(t.Context(), identitysdk.RequestIdentity{Principal: principal})
			request := httptest.NewRequest(http.MethodGet, "/monitoring/v2/snapshot", nil).WithContext(ctx)
			response := httptest.NewRecorder()
			adapter.Handler().ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status=%d want=%d body=%s", response.Code, test.want, response.Body.String())
			}
		})
	}
	if binding.calls != 1 {
		t.Fatalf("snapshot calls=%d want=1", binding.calls)
	}
}

func TestSurfaceProtectsSensitiveTraceDetailAndNeverUsesURLQuery(t *testing.T) {
	binding := &snapshotBindingStub{}
	adapter, err := NewAdapter(binding)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := json.Marshal(contract.TraceDetailRequest{
		ContractVersion: contract.TraceDetailContractVersion, Owner: "agent", OwnerExecutionID: "run-1",
		SpanKind: "model", OperationKey: "agent.conversation.model",
	})

	unauthenticated := httptest.NewRecorder()
	adapter.Handler().ServeHTTP(unauthenticated, httptest.NewRequest(http.MethodPost, "/monitoring/v2/trace-details/resolve", bytes.NewReader(payload)))
	if unauthenticated.Code != http.StatusUnauthorized || binding.detailCalls != 0 {
		t.Fatalf("unauthenticated status=%d calls=%d", unauthenticated.Code, binding.detailCalls)
	}

	now := time.Now().UTC()
	for _, test := range []struct {
		name  string
		scope identitysdk.DataScope
		want  int
	}{{"all", identitysdk.DataScopeAll, http.StatusOK}, {"owner", identitysdk.DataScopeOwner, http.StatusForbidden}} {
		t.Run(test.name, func(t *testing.T) {
			principal := metricsPrincipal(now, monitoringsdk.ActionMonitoringTraceDetailRead, monitoringsdk.ActionMonitoringTraceDetailRead, test.scope)
			ctx := identitysdk.WithRequestIdentity(t.Context(), identitysdk.RequestIdentity{Principal: principal})
			request := httptest.NewRequest(http.MethodPost, "/monitoring/v2/trace-details/resolve", bytes.NewReader(payload)).WithContext(ctx)
			response := httptest.NewRecorder()
			adapter.Handler().ServeHTTP(response, request)
			if response.Code != test.want {
				t.Fatalf("status=%d want=%d body=%s", response.Code, test.want, response.Body.String())
			}
			if response.Code == http.StatusOK && (response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff") {
				t.Fatalf("sensitive response headers=%v", response.Header())
			}
		})
	}
	if binding.detailCalls != 1 {
		t.Fatalf("detail calls=%d want=1", binding.detailCalls)
	}
}

func TestSurfaceExecutesOnlyDeclaredControlWithBothUnrestrictedPermissions(t *testing.T) {
	now := time.Now().UTC()
	descriptor := contract.SealOwnerDescriptor(contract.OwnerDescriptor{
		Owner: "report", Module: "report", Service: "domainry-runtime", Topology: "module", FreshnessSeconds: 60,
		ControlKeys: []string{"report.retry_snapshot"},
	})
	binding := &snapshotBindingStub{snapshot: contract.ObservationEnvelope{
		ContractVersion: contract.Version, ObservedAt: now, RuntimeID: "runtime", Identity: contract.Identity{ServiceName: "domainry-runtime"},
		Owners: []contract.OwnerObservation{{
			Descriptor: descriptor, ObservedAt: now, Status: contract.OwnerStatusDegraded,
			Capacities: []contract.CapacityObservation{}, Queues: []contract.QueueObservation{}, Dependencies: []contract.DependencyObservation{}, SLOInputs: []contract.SLOInput{},
			Controls: []contract.ControlDescriptor{{Key: "report.retry_snapshot", Label: "Retry failed Report snapshot", Effect: "write", Risk: "medium", Permission: "report.snapshots.refresh"}},
		}}, Errors: []contract.CollectionError{},
	}}
	adapter, err := NewAdapter(binding)
	if err != nil {
		t.Fatal(err)
	}
	command := contract.ControlRequest{ContractVersion: contract.ControlContractVersion, Owner: "report", Control: "report.retry_snapshot", ResourceType: "report", ResourceID: "sales", Reason: "Recover failed snapshot"}
	payload, _ := json.Marshal(command)

	request := httptest.NewRequest(http.MethodPost, "/monitoring/v2/controls/execute", bytes.NewReader(payload))
	request.Header.Set("Idempotency-Key", "control-1")
	unauthenticated := httptest.NewRecorder()
	adapter.Handler().ServeHTTP(unauthenticated, request)
	if unauthenticated.Code != http.StatusUnauthorized || binding.controlCalls != 0 {
		t.Fatalf("unauthenticated status=%d calls=%d", unauthenticated.Code, binding.controlCalls)
	}

	globalOnly := metricsPrincipal(now, monitoringsdk.ActionMonitoringControlExecute, monitoringsdk.ActionMonitoringControlExecute, identitysdk.DataScopeAll)
	request = httptest.NewRequest(http.MethodPost, "/monitoring/v2/controls/execute", bytes.NewReader(payload))
	request.Header.Set("Idempotency-Key", "control-1")
	request = request.WithContext(identitysdk.WithRequestIdentity(t.Context(), identitysdk.RequestIdentity{Principal: globalOnly}))
	denied := httptest.NewRecorder()
	adapter.Handler().ServeHTTP(denied, request)
	if denied.Code != http.StatusForbidden || binding.controlCalls != 0 {
		t.Fatalf("owner permission status=%d calls=%d body=%s", denied.Code, binding.controlCalls, denied.Body.String())
	}

	allowed := addUnrestrictedPermission(globalOnly, "report.snapshots.refresh")
	request = httptest.NewRequest(http.MethodPost, "/monitoring/v2/controls/execute", bytes.NewReader(payload))
	request.Header.Set("Idempotency-Key", "control-1")
	request = request.WithContext(identitysdk.WithRequestIdentity(t.Context(), identitysdk.RequestIdentity{Principal: allowed}))
	response := httptest.NewRecorder()
	adapter.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusOK || binding.controlCalls != 1 || response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("status=%d calls=%d headers=%v body=%s", response.Code, binding.controlCalls, response.Header(), response.Body.String())
	}

	unknown := command
	unknown.Control = "report.unknown"
	payload, _ = json.Marshal(unknown)
	request = httptest.NewRequest(http.MethodPost, "/monitoring/v2/controls/execute", bytes.NewReader(payload))
	request.Header.Set("Idempotency-Key", "control-2")
	request = request.WithContext(identitysdk.WithRequestIdentity(t.Context(), identitysdk.RequestIdentity{Principal: allowed}))
	notFound := httptest.NewRecorder()
	adapter.Handler().ServeHTTP(notFound, request)
	if notFound.Code != http.StatusNotFound || binding.controlCalls != 1 {
		t.Fatalf("unknown status=%d calls=%d body=%s", notFound.Code, binding.controlCalls, notFound.Body.String())
	}
}
