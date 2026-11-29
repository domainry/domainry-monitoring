package module

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/domainry/domainry-foundation/httpresponse"
	"github.com/domainry/domainry-foundation/modulehttp"
	identitysdk "github.com/domainry/domainry-identity-sdk"
	monitoringsdk "github.com/domainry/domainry-monitoring-sdk"
)

type adapter struct {
	binding monitoringsdk.Binding
	mux     *http.ServeMux
	routes  []modulehttp.Route
}

func (*adapter) ContractVersion() string { return modulehttp.ContractVersion }
func (*adapter) Owner() string           { return monitoringsdk.MonitoringHTTPAdapterContract().Owner }
func (*adapter) Name() string            { return monitoringsdk.MonitoringHTTPAdapterContract().Name }
func (s *adapter) Routes() []modulehttp.Route {
	return append([]modulehttp.Route(nil), s.routes...)
}
func monitoringRoutes() ([]modulehttp.Route, error) {
	contract := monitoringsdk.MonitoringHTTPAdapterContract()
	routes := make([]modulehttp.Route, 0, len(contract.Routes))
	for _, declared := range contract.Routes {
		route, err := modulehttp.RouteFromAction(declared.Action)
		if err != nil {
			return nil, fmt.Errorf("project Monitoring Action %q: %w", declared.Action.Key, err)
		}
		routes = append(routes, route)
	}
	return routes, nil
}

// CapabilityRoutes returns the immutable source-owned route manifest used by
// the public capability contract.
func CapabilityRoutes() ([]modulehttp.Route, error) {
	return monitoringRoutes()
}
func (s *adapter) Handler() http.Handler { return s.mux }

func NewAdapter(binding monitoringsdk.Binding) (modulehttp.Adapter, error) {
	if binding == nil {
		return nil, errors.New("Monitoring binding is unavailable")
	}
	routes, err := monitoringRoutes()
	if err != nil {
		return nil, err
	}
	s := &adapter{binding: binding, mux: http.NewServeMux(), routes: routes}
	handlers := map[string]http.HandlerFunc{monitoringsdk.ActionMonitoringSnapshotRead: s.snapshot}
	for _, route := range routes {
		handler, found := handlers[route.Action.Key]
		if !found {
			return nil, fmt.Errorf("Monitoring Action %q has no HTTP handler", route.Action.Key)
		}
		s.mux.HandleFunc(route.Pattern(), handler)
		delete(handlers, route.Action.Key)
	}
	if len(handlers) != 0 {
		return nil, errors.New("Monitoring HTTP handler and Action route inventories differ")
	}
	return s, nil
}

func (s *adapter) snapshot(w http.ResponseWriter, r *http.Request) {
	principal, ok := identitysdk.PrincipalFromContext(r.Context())
	if !ok {
		writeModuleError(w, r, http.StatusUnauthorized, "backend.monitoring.authentication_required")
		return
	}
	if !hasUnrestrictedPermission(principal, monitoringsdk.ActionMonitoringSnapshotRead, time.Now()) {
		writeModuleError(w, r, http.StatusForbidden, "backend.monitoring.snapshot_scope_denied")
		return
	}
	snapshot, err := s.binding.Snapshot(r.Context())
	if err != nil {
		writeModuleError(w, r, http.StatusServiceUnavailable, "backend.monitoring.snapshot_unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpresponse.WriteJSON(w, http.StatusOK, snapshot)
}

func writeModuleError(w http.ResponseWriter, r *http.Request, status int, code string) {
	w.Header().Set("Cache-Control", "no-store")
	httpresponse.WriteError(w, r, httpresponse.Failure{Status: status, Code: code})
}

var _ modulehttp.Adapter = (*adapter)(nil)
