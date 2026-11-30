package saas

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	stdhttp "net/http"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/domainry/domainry-foundation/httpresponse"
	identitysdk "github.com/domainry/domainry-identity-sdk"
	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
	monitoringapplication "github.com/domainry/domainry-monitoring/internal/application/monitoring"
)

var (
	stableTraceFilter = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/-]{0,127}$`)
	stableTraceID     = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)
)

const productMutationMaxBytes = 32 << 10

// ProductGuard applies Identity authentication and one exact permission to a
// browser-facing product route. Internal collection endpoints deliberately use
// the separate service credential boundary below.
type ProductGuard func(permission string, next stdhttp.Handler) stdhttp.Handler

type Options struct {
	Queries                  *monitoringapplication.QueryService
	DiagnosisSummaries       *monitoringapplication.DiagnosisSummaryService
	Controls                 *monitoringapplication.ControlService
	Operators                *monitoringapplication.OperatorService
	TraceCuration            *monitoringapplication.TraceCurationService
	WebRoot                  string
	AllowUnauthenticatedRead bool
	ProductGuard             ProductGuard
}
type Handler struct {
	queries                  *monitoringapplication.QueryService
	diagnosisSummaryService  *monitoringapplication.DiagnosisSummaryService
	controlService           *monitoringapplication.ControlService
	operatorService          *monitoringapplication.OperatorService
	traceCurationService     *monitoringapplication.TraceCurationService
	webRoot                  string
	allowUnauthenticatedRead bool
	productGuard             ProductGuard
	mux                      *stdhttp.ServeMux
}

func New(options Options) (*Handler, error) {
	handler := &Handler{
		queries: options.Queries, diagnosisSummaryService: options.DiagnosisSummaries, controlService: options.Controls, operatorService: options.Operators, traceCurationService: options.TraceCuration, webRoot: strings.TrimSpace(options.WebRoot),
		allowUnauthenticatedRead: options.AllowUnauthenticatedRead, productGuard: options.ProductGuard, mux: stdhttp.NewServeMux(),
	}
	if handler.queries != nil && !handler.allowUnauthenticatedRead && handler.productGuard == nil {
		return nil, errors.New("monitoring product Identity guard is required")
	}
	if handler.controlService != nil && (handler.allowUnauthenticatedRead || handler.productGuard == nil) {
		return nil, errors.New("monitoring recovery controls require the authenticated product boundary")
	}
	if handler.operatorService != nil && (handler.allowUnauthenticatedRead || handler.productGuard == nil) {
		return nil, errors.New("monitoring operator state requires the authenticated product boundary")
	}
	if handler.traceCurationService != nil && (handler.allowUnauthenticatedRead || handler.productGuard == nil) {
		return nil, errors.New("monitoring trace curation requires the authenticated product boundary")
	}
	if handler.diagnosisSummaryService != nil && handler.diagnosisSummaryService.Configured() && (handler.allowUnauthenticatedRead || handler.productGuard == nil) {
		return nil, errors.New("configured AI diagnosis requires the authenticated product boundary")
	}
	if handler.webRoot != "" {
		info, err := os.Stat(handler.webRoot)
		if err != nil || !info.IsDir() {
			return nil, errors.New("monitoring web root is invalid")
		}
	}
	handler.register()
	return handler, nil
}

func (s *Handler) Routes() stdhttp.Handler {
	return s.mux
}

func (s *Handler) register() {
	s.mux.HandleFunc("GET /live", func(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
		writeJSON(w, stdhttp.StatusOK, map[string]string{"status": "ok"})
	})
	s.mux.HandleFunc("GET /ready", func(w stdhttp.ResponseWriter, _ *stdhttp.Request) {
		writeJSON(w, stdhttp.StatusOK, map[string]string{"status": "ok"})
	})
	if s.queries != nil {
		s.mux.Handle("GET /api/monitoring/v2/overview", s.productRead(monitoringapplication.PermissionOverviewRead, stdhttp.HandlerFunc(s.overview)))
		s.mux.Handle("GET /api/monitoring/v2/services", s.productRead(monitoringapplication.PermissionOverviewRead, stdhttp.HandlerFunc(s.services)))
		s.mux.Handle("GET /api/monitoring/v2/modules", s.productRead(monitoringapplication.PermissionOverviewRead, stdhttp.HandlerFunc(s.modules)))
		s.mux.Handle("GET /api/monitoring/v2/controls", s.productRead(monitoringapplication.PermissionOverviewRead, stdhttp.HandlerFunc(s.controls)))
		s.mux.Handle("GET /api/monitoring/v2/capacities", s.productRead(monitoringapplication.PermissionCapacityRead, stdhttp.HandlerFunc(s.capacity)))
		s.mux.Handle("GET /api/monitoring/v2/capacity-report", s.productRead(monitoringapplication.PermissionCapacityRead, stdhttp.HandlerFunc(s.capacityReport)))
		s.mux.Handle("GET /api/monitoring/v2/queues", s.productRead(monitoringapplication.PermissionCapacityRead, stdhttp.HandlerFunc(s.queues)))
		s.mux.Handle("GET /api/monitoring/v2/diagnoses", s.productRead(monitoringapplication.PermissionOverviewRead, stdhttp.HandlerFunc(s.diagnoses)))
		s.mux.Handle("GET /api/monitoring/v2/alerts", s.productRead(monitoringapplication.PermissionAlertRead, stdhttp.HandlerFunc(s.alerts)))
		s.mux.Handle("GET /api/monitoring/v2/traces", s.productRead(monitoringapplication.PermissionTraceRead, stdhttp.HandlerFunc(s.traces)))
		s.mux.Handle("GET /api/monitoring/v2/traces/compare", s.productRead(monitoringapplication.PermissionTraceRead, stdhttp.HandlerFunc(s.compareTraces)))
		s.mux.Handle("GET /api/monitoring/v2/executions", s.productRead(monitoringapplication.PermissionTraceRead, stdhttp.HandlerFunc(s.executionTimeline)))
		s.mux.Handle("GET /api/monitoring/v2/trace-curation", s.productRead(monitoringapplication.PermissionTraceRead, stdhttp.HandlerFunc(s.traceCuration)))
		s.mux.Handle("GET /api/monitoring/v2/traces/{traceID}/link", s.productRead(monitoringapplication.PermissionTraceRead, stdhttp.HandlerFunc(s.traceLink)))
		s.mux.Handle("GET /api/monitoring/v2/logs", s.productRead(monitoringapplication.PermissionLogRead, stdhttp.HandlerFunc(s.logs)))
		s.mux.Handle("GET /api/monitoring/v2/pipeline", s.productRead(monitoringapplication.PermissionPipelineRead, stdhttp.HandlerFunc(s.pipeline)))
	}
	if s.diagnosisSummaryService != nil {
		s.mux.Handle("POST /api/monitoring/v2/diagnosis-summary", s.productRead(monitoringapplication.PermissionOverviewRead, stdhttp.HandlerFunc(s.diagnosisSummary)))
	}
	if s.controlService != nil {
		s.mux.Handle("POST /api/monitoring/v2/controls/{owner}/{control}", s.productWrite(monitoringapplication.PermissionControlExecute, stdhttp.HandlerFunc(s.executeControl)))
	}
	if s.operatorService != nil {
		s.mux.Handle("POST /api/monitoring/v2/incidents/acknowledgements", s.productWrite(monitoringapplication.PermissionAlertManage, stdhttp.HandlerFunc(s.acknowledgeIncident)))
		s.mux.Handle("POST /api/monitoring/v2/incidents/notes", s.productWrite(monitoringapplication.PermissionAlertManage, stdhttp.HandlerFunc(s.addIncidentNote)))
		s.mux.Handle("POST /api/monitoring/v2/maintenance-windows", s.productWrite(monitoringapplication.PermissionAlertManage, stdhttp.HandlerFunc(s.createMaintenance)))
		s.mux.Handle("DELETE /api/monitoring/v2/maintenance-windows/{id}", s.productWrite(monitoringapplication.PermissionAlertManage, stdhttp.HandlerFunc(s.cancelMaintenance)))
	}
	if s.traceCurationService != nil {
		s.mux.Handle("POST /api/monitoring/v2/trace-feedback", s.productWrite(monitoringapplication.PermissionTraceFeedbackManage, stdhttp.HandlerFunc(s.addTraceFeedback)))
		s.mux.Handle("POST /api/monitoring/v2/evaluation-cases", s.productWrite(monitoringapplication.PermissionEvaluationCaseManage, stdhttp.HandlerFunc(s.createEvaluationCase)))
	}
	if s.webRoot != "" {
		s.mux.Handle("GET /", s.web())
	}
}

func (s *Handler) productRead(permission string, next stdhttp.Handler) stdhttp.Handler {
	if s.allowUnauthenticatedRead {
		return next
	}
	return s.productGuard(permission, next)
}

func (s *Handler) productWrite(permission string, next stdhttp.Handler) stdhttp.Handler {
	return s.productGuard(permission, next)
}

func (s *Handler) overview(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	writeJSON(w, stdhttp.StatusOK, s.queries.Overview(r.Context()))
}

func (s *Handler) diagnosisSummary(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, stdhttp.StatusOK, s.diagnosisSummaryService.Generate(ctx))
}

func (s *Handler) services(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	writeJSON(w, stdhttp.StatusOK, s.queries.Services(r.Context()))
}

func (s *Handler) modules(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	writeJSON(w, stdhttp.StatusOK, s.queries.Modules(r.Context()))
}

func (s *Handler) controls(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	result := s.queries.Controls(r.Context())
	result.ExecutionEnabled = s.controlService != nil
	writeJSON(w, stdhttp.StatusOK, result)
}

type recoveryControlInput struct {
	ResourceType      string `json:"resource_type,omitempty"`
	ResourceID        string `json:"resource_id,omitempty"`
	Reason            string `json:"reason"`
	Reference         string `json:"reference,omitempty"`
	ExpectedRevision  *int64 `json:"expected_revision,omitempty"`
	AlertFingerprint  string `json:"alert_fingerprint"`
	VerificationProof string `json:"verification_proof,omitempty"`
}

func (s *Handler) executeControl(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	r.Body = stdhttp.MaxBytesReader(w, r.Body, productMutationMaxBytes)
	var input recoveryControlInput
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeProductError(w, r, stdhttp.StatusBadRequest, "monitoring.control_invalid")
		return
	}
	request := monitoringcontract.ControlRequest{
		ContractVersion: monitoringcontract.ControlContractVersion,
		Owner:           strings.TrimSpace(r.PathValue("owner")), Control: strings.TrimSpace(r.PathValue("control")),
		ResourceType: input.ResourceType, ResourceID: input.ResourceID, Reason: input.Reason, Reference: input.Reference, ExpectedRevision: input.ExpectedRevision,
	}
	identity, ok := identitysdk.RequestIdentityFromContext(r.Context())
	if !ok || !identity.Principal.Known || strings.TrimSpace(identity.AccessToken) == "" || strings.TrimSpace(identity.Principal.WorkspaceID) == "" {
		writeProductError(w, r, stdhttp.StatusUnauthorized, "monitoring.control_identity_required")
		return
	}
	receipt, err := s.controlService.Execute(r.Context(), monitoringapplication.RecoveryControlCommand{
		Request: request,
		Credential: monitoringapplication.ControlCredential{
			Authorization: "Bearer " + identity.AccessToken, WorkspaceID: identity.Principal.WorkspaceID,
		},
		IdempotencyKey: r.Header.Get("Idempotency-Key"), AlertFingerprint: input.AlertFingerprint, VerificationProof: input.VerificationProof,
	})
	if err != nil {
		status, code := recoveryControlFailure(err)
		writeProductError(w, r, status, code)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, stdhttp.StatusOK, receipt)
}

func recoveryControlFailure(err error) (int, string) {
	switch monitoringapplication.RecoveryControlErrorCodeOf(err) {
	case monitoringapplication.RecoveryControlErrorInvalid:
		return stdhttp.StatusBadRequest, "monitoring.control_invalid"
	case monitoringapplication.RecoveryControlErrorAlertUnavailable:
		return stdhttp.StatusServiceUnavailable, "monitoring.control_alerts_unavailable"
	case monitoringapplication.RecoveryControlErrorAlertNotActive:
		return stdhttp.StatusConflict, "monitoring.control_alert_not_active"
	}
	switch monitoringcontract.ControlErrorCodeOf(err) {
	case monitoringcontract.ControlErrorInvalid:
		return stdhttp.StatusBadRequest, "monitoring.control_invalid"
	case monitoringcontract.ControlErrorDenied:
		return stdhttp.StatusForbidden, "monitoring.control_denied"
	case monitoringcontract.ControlErrorNotFound:
		return stdhttp.StatusNotFound, "monitoring.control_not_found"
	case monitoringcontract.ControlErrorConflict, monitoringcontract.ControlErrorInProgress:
		return stdhttp.StatusConflict, "monitoring.control_conflict"
	case monitoringcontract.ControlErrorAuditUnavailable:
		return stdhttp.StatusServiceUnavailable, "monitoring.control_audit_unavailable"
	default:
		return stdhttp.StatusServiceUnavailable, "monitoring.control_unavailable"
	}
}

func writeProductError(w stdhttp.ResponseWriter, r *stdhttp.Request, status int, code string) {
	httpresponse.WriteError(w, r, httpresponse.Failure{Status: status, Code: code})
}

func (s *Handler) capacity(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	writeJSON(w, stdhttp.StatusOK, s.queries.Capacity(r.Context()))
}

func (s *Handler) capacityReport(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	writeJSON(w, stdhttp.StatusOK, s.queries.CapacityReport(r.Context()))
}

func (s *Handler) queues(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	writeJSON(w, stdhttp.StatusOK, s.queries.Queues(r.Context()))
}

func (s *Handler) diagnoses(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	writeJSON(w, stdhttp.StatusOK, s.queries.Capacity(r.Context()))
}

func (s *Handler) alerts(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	alerts, err := s.queries.Alerts(r.Context())
	if err != nil {
		httpresponse.WriteError(w, r, httpresponse.Failure{Status: stdhttp.StatusServiceUnavailable, Code: "monitoring.alerts_unavailable"})
		return
	}
	if s.operatorService == nil {
		writeJSON(w, stdhttp.StatusOK, map[string]any{"alerts": alerts, "management_enabled": false, "incidents": []monitoringapplication.IncidentRecord{}, "maintenance_windows": []monitoringapplication.MaintenanceWindow{}})
		return
	}
	principal, ok := operatorPrincipal(r)
	if !ok {
		writeProductError(w, r, stdhttp.StatusUnauthorized, "monitoring.operator_identity_required")
		return
	}
	snapshot, err := s.operatorService.Snapshot(r.Context(), principal, alerts)
	if err != nil {
		writeProductError(w, r, stdhttp.StatusServiceUnavailable, "monitoring.operator_state_unavailable")
		return
	}
	writeJSON(w, stdhttp.StatusOK, map[string]any{"alerts": alerts, "management_enabled": true, "incidents": snapshot.Incidents, "maintenance_windows": snapshot.Maintenance})
}

type incidentAcknowledgementInput struct {
	Identity monitoringapplication.IncidentIdentity `json:"identity"`
	Note     string                                 `json:"note,omitempty"`
}

type incidentNoteInput struct {
	Identity monitoringapplication.IncidentIdentity `json:"identity"`
	Body     string                                 `json:"body,omitempty"`
}

type maintenanceInput struct {
	Scope     monitoringapplication.MaintenanceScope `json:"scope"`
	StartsAt  time.Time                              `json:"starts_at"`
	EndsAt    time.Time                              `json:"ends_at"`
	Reason    string                                 `json:"reason"`
	Reference string                                 `json:"reference,omitempty"`
}

type traceFeedbackInput struct {
	TraceID string `json:"trace_id"`
	Rating  string `json:"rating"`
	Note    string `json:"note,omitempty"`
}

type evaluationCaseInput struct {
	TraceID string `json:"trace_id"`
	Reason  string `json:"reason"`
}

func (s *Handler) acknowledgeIncident(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	var input incidentAcknowledgementInput
	if !decodeProductMutation(w, r, &input) {
		return
	}
	principal, ok := operatorPrincipal(r)
	if !ok {
		writeProductError(w, r, stdhttp.StatusUnauthorized, "monitoring.operator_identity_required")
		return
	}
	record, err := s.operatorService.Acknowledge(r.Context(), monitoringapplication.IncidentAcknowledgeCommand{Identity: input.Identity, Note: input.Note, Principal: principal, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	writeOperatorResult(w, r, record, err)
}

func (s *Handler) addIncidentNote(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	var input incidentNoteInput
	if !decodeProductMutation(w, r, &input) {
		return
	}
	principal, ok := operatorPrincipal(r)
	if !ok {
		writeProductError(w, r, stdhttp.StatusUnauthorized, "monitoring.operator_identity_required")
		return
	}
	record, err := s.operatorService.AddNote(r.Context(), monitoringapplication.IncidentNoteCommand{Identity: input.Identity, Body: input.Body, Principal: principal, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	writeOperatorResult(w, r, record, err)
}

func (s *Handler) createMaintenance(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	var input maintenanceInput
	if !decodeProductMutation(w, r, &input) {
		return
	}
	principal, ok := operatorPrincipal(r)
	if !ok {
		writeProductError(w, r, stdhttp.StatusUnauthorized, "monitoring.operator_identity_required")
		return
	}
	window, err := s.operatorService.CreateMaintenance(r.Context(), monitoringapplication.MaintenanceCreateCommand{Scope: input.Scope, StartsAt: input.StartsAt, EndsAt: input.EndsAt, Reason: input.Reason, Reference: input.Reference, Principal: principal, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	writeOperatorResult(w, r, window, err)
}

func (s *Handler) cancelMaintenance(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	principal, ok := operatorPrincipal(r)
	if !ok {
		writeProductError(w, r, stdhttp.StatusUnauthorized, "monitoring.operator_identity_required")
		return
	}
	window, err := s.operatorService.CancelMaintenance(r.Context(), monitoringapplication.MaintenanceCancelCommand{ID: r.PathValue("id"), Principal: principal, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	writeOperatorResult(w, r, window, err)
}

func (s *Handler) traceCuration(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	if s.traceCurationService == nil {
		writeJSON(w, stdhttp.StatusOK, monitoringapplication.TraceCurationSnapshot{
			GeneratedAt: time.Now().UTC(), ManagementEnabled: false, Feedback: []monitoringapplication.TraceFeedback{},
			EvaluationCases: []monitoringapplication.EvaluationCase{}, QualityTrend: []monitoringapplication.QualityTrendPoint{},
		})
		return
	}
	principal, ok := operatorPrincipal(r)
	if !ok {
		writeProductError(w, r, stdhttp.StatusUnauthorized, "monitoring.operator_identity_required")
		return
	}
	snapshot, err := s.traceCurationService.Snapshot(r.Context(), principal)
	writeOperatorResult(w, r, snapshot, err)
}

func (s *Handler) addTraceFeedback(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	var input traceFeedbackInput
	if !decodeProductMutation(w, r, &input) {
		return
	}
	principal, ok := operatorPrincipal(r)
	if !ok {
		writeProductError(w, r, stdhttp.StatusUnauthorized, "monitoring.operator_identity_required")
		return
	}
	record, err := s.traceCurationService.AddFeedback(r.Context(), monitoringapplication.TraceFeedbackCommand{
		TraceID: input.TraceID, Rating: input.Rating, Note: input.Note, Principal: principal, IdempotencyKey: r.Header.Get("Idempotency-Key"),
	})
	writeOperatorResult(w, r, record, err)
}

func (s *Handler) createEvaluationCase(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	var input evaluationCaseInput
	if !decodeProductMutation(w, r, &input) {
		return
	}
	principal, ok := operatorPrincipal(r)
	if !ok {
		writeProductError(w, r, stdhttp.StatusUnauthorized, "monitoring.operator_identity_required")
		return
	}
	record, err := s.traceCurationService.CreateEvaluationCase(r.Context(), monitoringapplication.EvaluationCaseCommand{
		TraceID: input.TraceID, Reason: input.Reason, Principal: principal, IdempotencyKey: r.Header.Get("Idempotency-Key"),
	})
	writeOperatorResult(w, r, record, err)
}

func decodeProductMutation(w stdhttp.ResponseWriter, r *stdhttp.Request, target any) bool {
	r.Body = stdhttp.MaxBytesReader(w, r.Body, productMutationMaxBytes)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil || decoder.Decode(&struct{}{}) != io.EOF {
		writeProductError(w, r, stdhttp.StatusBadRequest, "monitoring.operator_request_invalid")
		return false
	}
	return true
}

func operatorPrincipal(r *stdhttp.Request) (monitoringapplication.OperatorPrincipal, bool) {
	identity, ok := identitysdk.RequestIdentityFromContext(r.Context())
	if !ok || !identity.Principal.Known || strings.TrimSpace(identity.Principal.WorkspaceID) == "" || strings.TrimSpace(identity.Principal.UserID) == "" {
		return monitoringapplication.OperatorPrincipal{}, false
	}
	return monitoringapplication.OperatorPrincipal{WorkspaceID: identity.Principal.WorkspaceID, SubjectID: identity.Principal.UserID}, true
}

func writeOperatorResult(w stdhttp.ResponseWriter, r *stdhttp.Request, result any, err error) {
	if err != nil {
		status, code := operatorFailure(err)
		writeProductError(w, r, status, code)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	writeJSON(w, stdhttp.StatusOK, result)
}

func operatorFailure(err error) (int, string) {
	switch monitoringapplication.OperatorStateErrorCodeOf(err) {
	case monitoringapplication.OperatorStateInvalid:
		return stdhttp.StatusBadRequest, "monitoring.operator_request_invalid"
	case monitoringapplication.OperatorStateConflict, monitoringapplication.OperatorStateAlertNotActive:
		return stdhttp.StatusConflict, "monitoring.operator_state_conflict"
	case monitoringapplication.OperatorStateNotFound:
		return stdhttp.StatusNotFound, "monitoring.operator_state_not_found"
	default:
		return stdhttp.StatusServiceUnavailable, "monitoring.operator_state_unavailable"
	}
}

func (s *Handler) traces(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	search, err := traceSearchFromRequest(r)
	if err != nil {
		httpresponse.WriteError(w, r, httpresponse.Failure{Status: stdhttp.StatusBadRequest, Code: "monitoring.trace_query_invalid"})
		return
	}
	result, err := s.queries.SearchTraces(r.Context(), search)
	if err != nil {
		httpresponse.WriteError(w, r, httpresponse.Failure{Status: stdhttp.StatusServiceUnavailable, Code: "monitoring.traces_unavailable"})
		return
	}
	writeJSON(w, stdhttp.StatusOK, result)
}

func (s *Handler) traceLink(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	link, err := s.queries.TraceLink(r.PathValue("traceID"))
	if err != nil {
		httpresponse.WriteError(w, r, httpresponse.Failure{Status: stdhttp.StatusBadRequest, Code: "monitoring.trace_id_invalid"})
		return
	}
	writeJSON(w, stdhttp.StatusOK, link)
}

func (s *Handler) compareTraces(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	left := strings.TrimSpace(r.URL.Query().Get("left"))
	right := strings.TrimSpace(r.URL.Query().Get("right"))
	if !stableTraceID.MatchString(left) || !stableTraceID.MatchString(right) || strings.EqualFold(left, right) {
		httpresponse.WriteError(w, r, httpresponse.Failure{Status: stdhttp.StatusBadRequest, Code: "monitoring.trace_compare_invalid"})
		return
	}
	comparison, err := s.queries.CompareTraces(r.Context(), left, right)
	if err != nil {
		httpresponse.WriteError(w, r, httpresponse.Failure{Status: stdhttp.StatusServiceUnavailable, Code: "monitoring.trace_compare_unavailable"})
		return
	}
	writeJSON(w, stdhttp.StatusOK, comparison)
}

func (s *Handler) executionTimeline(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	search, err := traceSearchFromRequest(r)
	if err != nil || (search.ThreadID == "" && (search.Owner == "" || search.ExecutionID == "")) || (search.ThreadID != "" && search.ExecutionID != "") {
		httpresponse.WriteError(w, r, httpresponse.Failure{Status: stdhttp.StatusBadRequest, Code: "monitoring.execution_query_invalid"})
		return
	}
	timeline, err := s.queries.ExecutionTimeline(r.Context(), search)
	if err != nil {
		httpresponse.WriteError(w, r, httpresponse.Failure{Status: stdhttp.StatusServiceUnavailable, Code: "monitoring.execution_unavailable"})
		return
	}
	writeJSON(w, stdhttp.StatusOK, timeline)
}

func (s *Handler) logs(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	query := r.URL.Query()
	start, startErr := time.Parse(time.RFC3339Nano, query.Get("start"))
	end, endErr := time.Parse(time.RFC3339Nano, query.Get("end"))
	limit, limitErr := strconv.Atoi(query.Get("limit"))
	traceID := strings.TrimSpace(query.Get("trace_id"))
	if startErr != nil || endErr != nil || limitErr != nil || traceID == "" || !end.After(start) || end.Sub(start) > time.Hour || limit < 1 || limit > 1000 {
		httpresponse.WriteError(w, r, httpresponse.Failure{Status: stdhttp.StatusBadRequest, Code: "monitoring.log_query_invalid"})
		return
	}
	logs, err := s.queries.TraceLogs(r.Context(), traceID, start, end, limit)
	if err != nil {
		httpresponse.WriteError(w, r, httpresponse.Failure{Status: stdhttp.StatusServiceUnavailable, Code: "monitoring.logs_unavailable"})
		return
	}
	writeJSON(w, stdhttp.StatusOK, map[string]any{"logs": logs})
}

func (s *Handler) pipeline(w stdhttp.ResponseWriter, r *stdhttp.Request) {
	writeJSON(w, stdhttp.StatusOK, s.queries.Pipeline(r.Context()))
}

func traceSearchFromRequest(r *stdhttp.Request) (monitoringapplication.TraceSearch, error) {
	query := r.URL.Query()
	start, err := time.Parse(time.RFC3339Nano, query.Get("start"))
	if err != nil {
		return monitoringapplication.TraceSearch{}, errors.New("trace start is invalid")
	}
	end, err := time.Parse(time.RFC3339Nano, query.Get("end"))
	if err != nil {
		return monitoringapplication.TraceSearch{}, errors.New("trace end is invalid")
	}
	limit, err := strconv.Atoi(query.Get("limit"))
	if err != nil {
		return monitoringapplication.TraceSearch{}, errors.New("trace limit is invalid")
	}
	minimumDuration := time.Duration(0)
	if encoded := strings.TrimSpace(query.Get("min_duration_ms")); encoded != "" {
		milliseconds, parseErr := strconv.ParseFloat(encoded, 64)
		if parseErr != nil || milliseconds < 0 || milliseconds > float64((24*time.Hour)/time.Millisecond) {
			return monitoringapplication.TraceSearch{}, errors.New("trace duration is invalid")
		}
		minimumDuration = time.Duration(milliseconds * float64(time.Millisecond))
	}
	search := monitoringapplication.TraceSearch{
		Start: start, End: end, Limit: limit,
		Service: query.Get("service"), Owner: query.Get("owner"), Module: query.Get("module"),
		SpanKind: query.Get("span_kind"), ExecutionID: query.Get("execution_id"), ThreadID: query.Get("thread_id"), Model: query.Get("model"), Tool: query.Get("tool"),
		Status: monitoringapplication.TraceStatus(query.Get("status")), MinimumDuration: minimumDuration,
	}
	for _, value := range []string{search.Service, search.Owner, search.Module, search.SpanKind, search.ExecutionID, search.ThreadID, search.Model, search.Tool} {
		value = strings.TrimSpace(value)
		if value != "" && !stableTraceFilter.MatchString(value) {
			return monitoringapplication.TraceSearch{}, errors.New("trace filter is invalid")
		}
	}
	return search, nil
}

func (s *Handler) web() stdhttp.Handler {
	root := os.DirFS(s.webRoot)
	files := stdhttp.FileServer(stdhttp.FS(root))
	return stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if _, err := fs.Stat(root, name); err != nil {
			name = "index.html"
		}
		if name == "index.html" {
			payload, err := fs.ReadFile(root, name)
			if err != nil {
				stdhttp.NotFound(w, r)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(stdhttp.StatusOK)
			_, _ = w.Write(payload)
			return
		}
		clone := r.Clone(r.Context())
		clone.URL.Path = "/" + name
		files.ServeHTTP(w, clone)
	})
}

func writeJSON(w stdhttp.ResponseWriter, status int, value any) {
	httpresponse.WriteJSON(w, status, value)
}
