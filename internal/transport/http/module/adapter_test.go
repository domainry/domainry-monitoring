package module

import (
	"context"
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
	mux.HandleFunc(routes[0].Pattern(), func(http.ResponseWriter, *http.Request) {})
	adapter := &adapter{mux: mux, routes: routes}
	if adapter.Owner() != contract.Owner || adapter.Name() != contract.Name {
		t.Fatalf("adapter identity=%s/%s contract=%s/%s", adapter.Owner(), adapter.Name(), contract.Owner, contract.Name)
	}
	routes = adapter.Routes()
	if len(routes) != 1 || routes[0].Pattern() != contract.Routes[0].Pattern() || routes[0].Action.Permission == nil || routes[0].Action.Permission.Key != monitoringsdk.ActionMonitoringSnapshotRead {
		t.Fatalf("adapter routes=%#v", routes)
	}
	if err := modulehttp.ValidateAdapter(adapter); err != nil {
		t.Fatal(err)
	}
}

type snapshotBindingStub struct {
	monitoringsdk.Binding
	calls int
}

func (binding *snapshotBindingStub) Snapshot(context.Context) (contract.ObservationEnvelope, error) {
	binding.calls++
	return contract.ObservationEnvelope{ContractVersion: contract.Version}, nil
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
