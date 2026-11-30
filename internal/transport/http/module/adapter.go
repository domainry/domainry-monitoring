package module

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/domainry/domainry-foundation/httpresponse"
	"github.com/domainry/domainry-foundation/modulehttp"
	"github.com/domainry/domainry-foundation/requestcontext"
	identitysdk "github.com/domainry/domainry-identity-sdk"
	monitoringsdk "github.com/domainry/domainry-monitoring-sdk"
	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
)

const moduleRequestMaxBytes = 16 << 10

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
	handlers := map[string]http.HandlerFunc{
		monitoringsdk.ActionMonitoringSnapshotRead:    s.snapshot,
		monitoringsdk.ActionMonitoringTraceDetailRead: s.traceDetail,
		monitoringsdk.ActionMonitoringControlExecute:  s.executeControl,
	}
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

func (s *adapter) traceDetail(w http.ResponseWriter, r *http.Request) {
	principal, ok := identitysdk.PrincipalFromContext(r.Context())
	if !ok {
		writeModuleError(w, r, http.StatusUnauthorized, "backend.monitoring.authentication_required")
		return
	}
	if !hasUnrestrictedPermission(principal, monitoringsdk.ActionMonitoringTraceDetailRead, time.Now()) {
		writeModuleError(w, r, http.StatusForbidden, "backend.monitoring.trace_detail_scope_denied")
		return
	}
	request, err := decodeTraceDetailRequest(w, r)
	if err != nil || request.Validate() != nil {
		writeModuleError(w, r, http.StatusBadRequest, "backend.monitoring.trace_detail_invalid")
		return
	}
	detail, err := s.binding.ResolveTraceDetail(r.Context(), request, monitoringcontract.TraceDetailPrincipal{
		WorkspaceID: principal.WorkspaceID, SubjectID: principal.UserID, RoleKey: principal.RoleKey,
		AuthorizationRevision: principal.AuthorizationRevision, RequestID: requestcontext.RequestIDOrNew(r.Context()),
	})
	if err != nil {
		status, code := traceDetailFailure(err)
		writeModuleError(w, r, status, code)
		return
	}
	if err := detail.ValidateFor(request); err != nil {
		writeModuleError(w, r, http.StatusServiceUnavailable, "backend.monitoring.trace_detail_unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpresponse.WriteJSON(w, http.StatusOK, detail)
}

func decodeTraceDetailRequest(w http.ResponseWriter, r *http.Request) (monitoringcontract.TraceDetailRequest, error) {
	var request monitoringcontract.TraceDetailRequest
	r.Body = http.MaxBytesReader(w, r.Body, moduleRequestMaxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return request, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return request, errors.New("Monitoring trace detail request has trailing JSON")
	}
	return request, nil
}

func (s *adapter) executeControl(w http.ResponseWriter, r *http.Request) {
	principal, ok := identitysdk.PrincipalFromContext(r.Context())
	if !ok {
		writeModuleError(w, r, http.StatusUnauthorized, "backend.monitoring.authentication_required")
		return
	}
	if !hasUnrestrictedPermission(principal, monitoringsdk.ActionMonitoringControlExecute, time.Now()) {
		writeModuleError(w, r, http.StatusForbidden, "backend.monitoring.control_scope_denied")
		return
	}
	idempotencyKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if err := monitoringcontract.ValidateControlIdempotencyKey(idempotencyKey); err != nil {
		writeModuleError(w, r, http.StatusBadRequest, "backend.monitoring.control_idempotency_key_required")
		return
	}
	request, err := decodeControlRequest(w, r)
	if err != nil || request.Validate() != nil {
		writeModuleError(w, r, http.StatusBadRequest, "backend.monitoring.control_invalid")
		return
	}
	snapshot, err := s.binding.Snapshot(r.Context())
	if err != nil {
		writeModuleError(w, r, http.StatusServiceUnavailable, "backend.monitoring.control_catalog_unavailable")
		return
	}
	control, status := declaredControl(snapshot, request.Owner, request.Control)
	switch status {
	case controlDeclarationUnavailable:
		writeModuleError(w, r, http.StatusServiceUnavailable, "backend.monitoring.control_catalog_unavailable")
		return
	case controlDeclarationNotFound:
		writeModuleError(w, r, http.StatusNotFound, "backend.monitoring.control_not_found")
		return
	}
	if !hasUnrestrictedPermission(principal, control.Permission, time.Now()) {
		writeModuleError(w, r, http.StatusForbidden, "backend.monitoring.control_owner_scope_denied")
		return
	}
	receipt, err := s.binding.ExecuteControl(r.Context(), request, monitoringcontract.ControlPrincipal{
		WorkspaceID: principal.WorkspaceID, SubjectID: principal.UserID, RoleKey: principal.RoleKey,
		AuthorizationRevision: principal.AuthorizationRevision, RequestID: requestcontext.RequestIDOrNew(r.Context()),
	}, idempotencyKey)
	if err != nil {
		status, code := controlFailure(err)
		writeModuleError(w, r, status, code)
		return
	}
	if err := receipt.ValidateFor(request); err != nil {
		writeModuleError(w, r, http.StatusServiceUnavailable, "backend.monitoring.control_unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	httpresponse.WriteJSON(w, http.StatusOK, receipt)
}

func decodeControlRequest(w http.ResponseWriter, r *http.Request) (monitoringcontract.ControlRequest, error) {
	var request monitoringcontract.ControlRequest
	r.Body = http.MaxBytesReader(w, r.Body, moduleRequestMaxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return request, err
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return request, errors.New("Monitoring control request has trailing JSON")
	}
	return request, nil
}

type controlDeclarationStatus int

const (
	controlDeclarationFound controlDeclarationStatus = iota
	controlDeclarationNotFound
	controlDeclarationUnavailable
)

func declaredControl(snapshot monitoringcontract.ObservationEnvelope, owner, key string) (monitoringcontract.ControlDescriptor, controlDeclarationStatus) {
	for _, observation := range snapshot.Owners {
		if observation.Descriptor.Owner != owner {
			continue
		}
		for _, control := range observation.Controls {
			if control.Key == key {
				return control, controlDeclarationFound
			}
		}
		if slices.Contains(observation.Descriptor.ControlKeys, key) {
			return monitoringcontract.ControlDescriptor{}, controlDeclarationUnavailable
		}
		return monitoringcontract.ControlDescriptor{}, controlDeclarationNotFound
	}
	return monitoringcontract.ControlDescriptor{}, controlDeclarationNotFound
}

func controlFailure(err error) (int, string) {
	switch monitoringcontract.ControlErrorCodeOf(err) {
	case monitoringcontract.ControlErrorInvalid:
		return http.StatusBadRequest, "backend.monitoring.control_invalid"
	case monitoringcontract.ControlErrorDenied:
		return http.StatusForbidden, "backend.monitoring.control_denied"
	case monitoringcontract.ControlErrorNotFound:
		return http.StatusNotFound, "backend.monitoring.control_not_found"
	case monitoringcontract.ControlErrorConflict, monitoringcontract.ControlErrorInProgress:
		return http.StatusConflict, "backend.monitoring.control_conflict"
	case monitoringcontract.ControlErrorAuditUnavailable:
		return http.StatusServiceUnavailable, "backend.monitoring.control_audit_unavailable"
	default:
		return http.StatusServiceUnavailable, "backend.monitoring.control_unavailable"
	}
}

func traceDetailFailure(err error) (int, string) {
	switch monitoringcontract.TraceDetailErrorCodeOf(err) {
	case monitoringcontract.TraceDetailErrorInvalid:
		return http.StatusBadRequest, "backend.monitoring.trace_detail_invalid"
	case monitoringcontract.TraceDetailErrorDenied:
		return http.StatusForbidden, "backend.monitoring.trace_detail_denied"
	case monitoringcontract.TraceDetailErrorNotFound:
		return http.StatusNotFound, "backend.monitoring.trace_detail_not_found"
	case monitoringcontract.TraceDetailErrorAuditUnavailable:
		return http.StatusServiceUnavailable, "backend.monitoring.trace_detail_audit_unavailable"
	default:
		return http.StatusServiceUnavailable, "backend.monitoring.trace_detail_unavailable"
	}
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
