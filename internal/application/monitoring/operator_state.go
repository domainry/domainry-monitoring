package monitoring

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
)

type OperatorPrincipal struct {
	WorkspaceID string
	SubjectID   string
}

func (principal OperatorPrincipal) validate() error {
	if !boundedOperatorText(principal.WorkspaceID, 256) || !boundedOperatorText(principal.SubjectID, 256) {
		return errors.New("Monitoring operator principal is invalid")
	}
	return nil
}

type IncidentIdentity struct {
	Fingerprint string    `json:"fingerprint"`
	AlertName   string    `json:"alert_name"`
	Owner       string    `json:"owner"`
	Service     string    `json:"service,omitempty"`
	StartedAt   time.Time `json:"started_at"`
}

func (identity IncidentIdentity) validate() error {
	if !alertFingerprintPattern.MatchString(identity.Fingerprint) || !boundedOperatorText(identity.AlertName, 128) ||
		!controlStableKey.MatchString(identity.Owner) || (identity.Service != "" && !controlStableKey.MatchString(identity.Service)) || identity.StartedAt.IsZero() {
		return errors.New("Monitoring incident identity is invalid")
	}
	return nil
}

func (identity IncidentIdentity) ID() string {
	payload, _ := json.Marshal(struct {
		Fingerprint string `json:"fingerprint"`
		AlertName   string `json:"alert_name"`
		Owner       string `json:"owner"`
		Service     string `json:"service"`
		StartedAt   string `json:"started_at"`
	}{identity.Fingerprint, identity.AlertName, identity.Owner, identity.Service, identity.StartedAt.UTC().Format(time.RFC3339Nano)})
	digest := sha256.Sum256(payload)
	return "incident_" + hex.EncodeToString(digest[:16])
}

type IncidentNote struct {
	ID        string    `json:"id"`
	Body      string    `json:"body"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

type IncidentRecord struct {
	ID                  string           `json:"id"`
	Identity            IncidentIdentity `json:"identity"`
	State               AlertState       `json:"state"`
	Acknowledged        bool             `json:"acknowledged"`
	AcknowledgedBy      string           `json:"acknowledged_by,omitempty"`
	AcknowledgedAt      time.Time        `json:"acknowledged_at,omitempty,omitzero"`
	AcknowledgementNote string           `json:"acknowledgement_note,omitempty"`
	Notes               []IncidentNote   `json:"notes"`
	CreatedAt           time.Time        `json:"created_at"`
	UpdatedAt           time.Time        `json:"updated_at"`
}

type MaintenanceScope struct {
	Owner     string `json:"owner"`
	Service   string `json:"service,omitempty"`
	AlertName string `json:"alert_name,omitempty"`
}

func (scope MaintenanceScope) validate() error {
	if !controlStableKey.MatchString(scope.Owner) || (scope.Service != "" && !controlStableKey.MatchString(scope.Service)) ||
		(scope.AlertName != "" && !boundedOperatorText(scope.AlertName, 128)) {
		return errors.New("Monitoring maintenance scope is invalid")
	}
	return nil
}

type MaintenanceWindow struct {
	ID          string           `json:"id"`
	Scope       MaintenanceScope `json:"scope"`
	StartsAt    time.Time        `json:"starts_at"`
	EndsAt      time.Time        `json:"ends_at"`
	Reason      string           `json:"reason"`
	Reference   string           `json:"reference,omitempty"`
	SilenceID   string           `json:"silence_id,omitempty"`
	Status      string           `json:"status"`
	CreatedBy   string           `json:"created_by"`
	CreatedAt   time.Time        `json:"created_at"`
	CancelledBy string           `json:"cancelled_by,omitempty"`
	CancelledAt time.Time        `json:"cancelled_at,omitempty,omitzero"`
}

const (
	MaintenanceProvisioning = "provisioning"
	MaintenanceScheduled    = "scheduled"
	MaintenanceActive       = "active"
	MaintenanceExpired      = "expired"
	MaintenanceCancelled    = "cancelled"
)

type OperatorSnapshot struct {
	GeneratedAt       time.Time           `json:"generated_at"`
	ManagementEnabled bool                `json:"management_enabled"`
	Incidents         []IncidentRecord    `json:"incidents"`
	Maintenance       []MaintenanceWindow `json:"maintenance_windows"`
}

type IncidentAcknowledgeCommand struct {
	Identity       IncidentIdentity
	Note           string
	Principal      OperatorPrincipal
	IdempotencyKey string
}

type IncidentNoteCommand struct {
	Identity       IncidentIdentity
	Body           string
	Principal      OperatorPrincipal
	IdempotencyKey string
}

type MaintenanceCreateCommand struct {
	Scope          MaintenanceScope
	StartsAt       time.Time
	EndsAt         time.Time
	Reason         string
	Reference      string
	Principal      OperatorPrincipal
	IdempotencyKey string
}

type MaintenanceCancelCommand struct {
	ID             string
	Principal      OperatorPrincipal
	IdempotencyKey string
}

type OperatorStateRepository interface {
	Incident(context.Context, OperatorPrincipal, string) (IncidentRecord, bool, error)
	Acknowledge(context.Context, IncidentAcknowledgeCommand, time.Time) (IncidentRecord, error)
	AddNote(context.Context, IncidentNoteCommand, string, time.Time) (IncidentRecord, error)
	ReserveMaintenance(context.Context, MaintenanceCreateCommand, string, time.Time) (MaintenanceWindow, error)
	ActivateMaintenance(context.Context, OperatorPrincipal, string, string) (MaintenanceWindow, error)
	Maintenance(context.Context, OperatorPrincipal, string) (MaintenanceWindow, bool, error)
	CancelMaintenance(context.Context, MaintenanceCancelCommand, time.Time) (MaintenanceWindow, error)
	Snapshot(context.Context, OperatorPrincipal, int) ([]IncidentRecord, []MaintenanceWindow, error)
}

type MaintenanceSilencer interface {
	Ensure(context.Context, MaintenanceWindow) (string, error)
	Delete(context.Context, string) error
}

type OperatorService struct {
	repository OperatorStateRepository
	alerts     AlertReader
	silences   MaintenanceSilencer
	now        func() time.Time
}

func NewOperatorService(repository OperatorStateRepository, alerts AlertReader, silences MaintenanceSilencer, now func() time.Time) (*OperatorService, error) {
	if repository == nil || alerts == nil || silences == nil {
		return nil, errors.New("Monitoring operator state dependencies are incomplete")
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &OperatorService{repository: repository, alerts: alerts, silences: silences, now: now}, nil
}

func (service *OperatorService) Acknowledge(ctx context.Context, command IncidentAcknowledgeCommand) (IncidentRecord, error) {
	if err := validateIncidentMutation(command.Identity, command.Principal, command.IdempotencyKey); err != nil || !boundedOptionalOperatorText(command.Note, 2048) {
		return IncidentRecord{}, operatorError(OperatorStateInvalid, err)
	}
	if err := service.requireActiveAlert(ctx, command.Identity); err != nil {
		return IncidentRecord{}, err
	}
	record, err := service.repository.Acknowledge(ctx, command, service.now().UTC())
	return record, classifyOperatorRepositoryError(err)
}

func (service *OperatorService) AddNote(ctx context.Context, command IncidentNoteCommand) (IncidentRecord, error) {
	if err := validateIncidentMutation(command.Identity, command.Principal, command.IdempotencyKey); err != nil || !boundedOperatorText(command.Body, 2048) {
		return IncidentRecord{}, operatorError(OperatorStateInvalid, err)
	}
	if _, found, err := service.repository.Incident(ctx, command.Principal, command.Identity.ID()); err != nil {
		return IncidentRecord{}, operatorError(OperatorStateUnavailable, err)
	} else if !found {
		if err = service.requireActiveAlert(ctx, command.Identity); err != nil {
			return IncidentRecord{}, err
		}
	}
	noteID, err := newOperatorID("note")
	if err != nil {
		return IncidentRecord{}, operatorError(OperatorStateUnavailable, err)
	}
	record, err := service.repository.AddNote(ctx, command, noteID, service.now().UTC())
	return record, classifyOperatorRepositoryError(err)
}

func (service *OperatorService) CreateMaintenance(ctx context.Context, command MaintenanceCreateCommand) (MaintenanceWindow, error) {
	now := service.now().UTC()
	if err := errors.Join(command.Scope.validate(), command.Principal.validate(), monitoringcontract.ValidateControlIdempotencyKey(command.IdempotencyKey)); err != nil ||
		command.StartsAt.IsZero() || command.EndsAt.IsZero() || !command.EndsAt.After(command.StartsAt) || !command.EndsAt.After(now) || command.EndsAt.Sub(command.StartsAt) > 90*24*time.Hour || command.StartsAt.After(now.Add(365*24*time.Hour)) ||
		!boundedOperatorText(command.Reason, 512) || !boundedOptionalOperatorText(command.Reference, 256) {
		return MaintenanceWindow{}, operatorError(OperatorStateInvalid, err)
	}
	maintenanceID, err := newOperatorID("maintenance")
	if err != nil {
		return MaintenanceWindow{}, operatorError(OperatorStateUnavailable, err)
	}
	window, err := service.repository.ReserveMaintenance(ctx, command, maintenanceID, now)
	if err != nil {
		return MaintenanceWindow{}, classifyOperatorRepositoryError(err)
	}
	if window.SilenceID != "" {
		window.Status = maintenanceStatus(window, now)
		return window, nil
	}
	silenceID, err := service.silences.Ensure(ctx, window)
	if err != nil {
		return MaintenanceWindow{}, operatorError(OperatorStateUnavailable, err)
	}
	window, err = service.repository.ActivateMaintenance(ctx, command.Principal, window.ID, silenceID)
	if err != nil {
		cleanupContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), 8*time.Second)
		defer cancel()
		_ = service.silences.Delete(cleanupContext, silenceID)
		return MaintenanceWindow{}, operatorError(OperatorStateUnavailable, err)
	}
	window.Status = maintenanceStatus(window, now)
	return window, nil
}

func (service *OperatorService) CancelMaintenance(ctx context.Context, command MaintenanceCancelCommand) (MaintenanceWindow, error) {
	if !boundedOperatorID(command.ID, "maintenance") || command.Principal.validate() != nil || monitoringcontract.ValidateControlIdempotencyKey(command.IdempotencyKey) != nil {
		return MaintenanceWindow{}, operatorError(OperatorStateInvalid, nil)
	}
	window, found, err := service.repository.Maintenance(ctx, command.Principal, command.ID)
	if err != nil {
		return MaintenanceWindow{}, operatorError(OperatorStateUnavailable, err)
	}
	if !found {
		return MaintenanceWindow{}, operatorError(OperatorStateNotFound, nil)
	}
	if !window.CancelledAt.IsZero() {
		window, err = service.repository.CancelMaintenance(ctx, command, service.now().UTC())
		window.Status = maintenanceStatus(window, service.now().UTC())
		return window, classifyOperatorRepositoryError(err)
	}
	if window.SilenceID != "" {
		if err = service.silences.Delete(ctx, window.SilenceID); err != nil {
			return MaintenanceWindow{}, operatorError(OperatorStateUnavailable, err)
		}
	}
	window, err = service.repository.CancelMaintenance(ctx, command, service.now().UTC())
	window.Status = maintenanceStatus(window, service.now().UTC())
	return window, classifyOperatorRepositoryError(err)
}

func (service *OperatorService) Snapshot(ctx context.Context, principal OperatorPrincipal, activeAlerts []AlertView) (OperatorSnapshot, error) {
	if err := principal.validate(); err != nil {
		return OperatorSnapshot{}, operatorError(OperatorStateInvalid, err)
	}
	now := service.now().UTC()
	incidents, maintenance, err := service.repository.Snapshot(ctx, principal, 200)
	if err != nil {
		return OperatorSnapshot{}, operatorError(OperatorStateUnavailable, err)
	}
	active := make(map[string]AlertState, len(activeAlerts))
	for _, alert := range activeAlerts {
		identity := IncidentIdentity{Fingerprint: alert.Fingerprint, AlertName: alert.Name, Owner: alert.Owner, Service: alert.Service, StartedAt: alert.StartedAt}
		active[identity.ID()] = alert.State
	}
	for index := range incidents {
		incidents[index].State = AlertStateResolved
		if state, found := active[incidents[index].ID]; found {
			incidents[index].State = state
		}
	}
	for index := range maintenance {
		maintenance[index].Status = maintenanceStatus(maintenance[index], now)
	}
	return OperatorSnapshot{GeneratedAt: now, ManagementEnabled: true, Incidents: incidents, Maintenance: maintenance}, nil
}

func (service *OperatorService) requireActiveAlert(ctx context.Context, identity IncidentIdentity) error {
	alerts, err := service.alerts.Active(ctx)
	if err != nil {
		return operatorError(OperatorStateUnavailable, err)
	}
	for _, alert := range alerts {
		if alert.Fingerprint == identity.Fingerprint && alert.Name == identity.AlertName && alert.Owner == identity.Owner && alert.Service == identity.Service && alert.StartedAt.Equal(identity.StartedAt) && (alert.State == AlertStateFiring || alert.State == AlertStateSuppressed) {
			return nil
		}
	}
	return operatorError(OperatorStateAlertNotActive, nil)
}

func validateIncidentMutation(identity IncidentIdentity, principal OperatorPrincipal, idempotencyKey string) error {
	return errors.Join(identity.validate(), principal.validate(), monitoringcontract.ValidateControlIdempotencyKey(idempotencyKey))
}

func maintenanceStatus(window MaintenanceWindow, now time.Time) string {
	if !window.CancelledAt.IsZero() {
		return MaintenanceCancelled
	}
	if window.SilenceID == "" {
		return MaintenanceProvisioning
	}
	if !now.Before(window.EndsAt) {
		return MaintenanceExpired
	}
	if now.Before(window.StartsAt) {
		return MaintenanceScheduled
	}
	return MaintenanceActive
}

type OperatorStateErrorCode string

const (
	OperatorStateInvalid        OperatorStateErrorCode = "invalid"
	OperatorStateConflict       OperatorStateErrorCode = "conflict"
	OperatorStateNotFound       OperatorStateErrorCode = "not_found"
	OperatorStateAlertNotActive OperatorStateErrorCode = "alert_not_active"
	OperatorStateUnavailable    OperatorStateErrorCode = "unavailable"
)

var (
	ErrOperatorStateConflict = errors.New("Monitoring operator state conflict")
	ErrOperatorStateNotFound = errors.New("Monitoring operator state not found")
)

type OperatorStateError struct {
	Code  OperatorStateErrorCode
	Cause error
}

func (failure *OperatorStateError) Error() string {
	return "Monitoring operator state " + string(failure.Code)
}
func (failure *OperatorStateError) Unwrap() error { return failure.Cause }

func OperatorStateErrorCodeOf(err error) OperatorStateErrorCode {
	var failure *OperatorStateError
	if errors.As(err, &failure) {
		return failure.Code
	}
	return OperatorStateUnavailable
}

func operatorError(code OperatorStateErrorCode, cause error) error {
	return &OperatorStateError{Code: code, Cause: cause}
}

func classifyOperatorRepositoryError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrOperatorStateConflict) {
		return operatorError(OperatorStateConflict, err)
	}
	if errors.Is(err, ErrOperatorStateNotFound) {
		return operatorError(OperatorStateNotFound, err)
	}
	return operatorError(OperatorStateUnavailable, err)
}

func newOperatorID(prefix string) (string, error) {
	var payload [16]byte
	if _, err := rand.Read(payload[:]); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(payload[:]), nil
}

func boundedOperatorID(value, prefix string) bool {
	suffix, found := strings.CutPrefix(value, prefix+"_")
	return found && len(suffix) == 32 && strings.IndexFunc(suffix, func(r rune) bool {
		return !((r >= 'a' && r <= 'f') || (r >= '0' && r <= '9'))
	}) < 0
}

func boundedOperatorText(value string, limit int) bool {
	return value != "" && len(value) <= limit && strings.TrimSpace(value) == value && strings.IndexFunc(value, unicode.IsControl) < 0
}

func boundedOptionalOperatorText(value string, limit int) bool {
	return value == "" || boundedOperatorText(value, limit)
}
