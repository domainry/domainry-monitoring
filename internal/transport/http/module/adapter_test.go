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
	if len(routes) != 2 || routes[0].Pattern() != contract.Routes[0].Pattern() || routes[1].Pattern() != contract.Routes[1].Pattern() || routes[0].Action.Permission == nil || routes[0].Action.Permission.Key != monitoringsdk.ActionMonitoringSnapshotRead || routes[1].Action.Permission == nil || routes[1].Action.Permission.Key != monitoringsdk.ActionMonitoringTraceDetailRead {
		t.Fatalf("adapter routes=%#v", routes)
	}
	if err := modulehttp.ValidateAdapter(adapter); err != nil {
		t.Fatal(err)
	}
}

type snapshotBindingStub struct {
	monitoringsdk.Binding
	calls       int
	detailCalls int
	detailErr   error
}

func (binding *snapshotBindingStub) Snapshot(context.Context) (contract.ObservationEnvelope, error) {
	binding.calls++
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
