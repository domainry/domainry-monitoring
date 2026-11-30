package monitoring

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"time"
	"unicode"

	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
)

const controlProofVersion = "domainry-monitoring-control-proof-v1"

var alertFingerprintPattern = regexp.MustCompile(`^[a-f0-9]{16,64}$`)

type ControlCredential struct {
	Authorization string
	WorkspaceID   string
}

func (credential ControlCredential) validate() error {
	authorization := strings.TrimSpace(credential.Authorization)
	workspaceID := strings.TrimSpace(credential.WorkspaceID)
	if len(authorization) < len("Bearer x") || len(authorization) > 8192 || !strings.HasPrefix(authorization, "Bearer ") || strings.IndexFunc(authorization, unicode.IsControl) >= 0 {
		return errors.New("Monitoring control authorization is invalid")
	}
	if workspaceID == "" || len(workspaceID) > 256 || strings.TrimSpace(workspaceID) != workspaceID || strings.IndexFunc(workspaceID, unicode.IsControl) >= 0 {
		return errors.New("Monitoring control workspace is invalid")
	}
	return nil
}

type ControlTarget interface {
	Execute(context.Context, monitoringcontract.ControlRequest, ControlCredential, string) (monitoringcontract.ControlReceipt, error)
}

type RecoveryControlCommand struct {
	Request           monitoringcontract.ControlRequest
	Credential        ControlCredential
	IdempotencyKey    string
	AlertFingerprint  string
	VerificationProof string
}

type ControlAlertVerification struct {
	Fingerprint  string             `json:"fingerprint"`
	Name         string             `json:"name"`
	State        AlertState         `json:"state"`
	Availability SignalAvailability `json:"availability"`
	StartedAt    time.Time          `json:"started_at"`
	ObservedAt   time.Time          `json:"observed_at"`
}

type RecoveryControlVerification struct {
	Status     string                                 `json:"status"`
	Source     monitoringcontract.ControlVerification `json:"source"`
	Alert      ControlAlertVerification               `json:"alert"`
	ObservedAt time.Time                              `json:"observed_at"`
}

type RecoveryControlReceipt struct {
	Control           monitoringcontract.ControlReceipt `json:"control"`
	Verification      RecoveryControlVerification       `json:"verification"`
	VerificationProof string                            `json:"verification_proof"`
}

const (
	RecoveryControlPending  = "pending"
	RecoveryControlVerified = "verified"
	RecoveryControlFailed   = "failed"

	AlertStateUnknown AlertState = "unknown"
)

type RecoveryControlErrorCode string

const (
	RecoveryControlErrorInvalid          RecoveryControlErrorCode = "invalid"
	RecoveryControlErrorAlertUnavailable RecoveryControlErrorCode = "alert_unavailable"
	RecoveryControlErrorAlertNotActive   RecoveryControlErrorCode = "alert_not_active"
	RecoveryControlErrorUnavailable      RecoveryControlErrorCode = "unavailable"
)

type RecoveryControlError struct {
	Code  RecoveryControlErrorCode
	Cause error
}

func (failure *RecoveryControlError) Error() string {
	if failure == nil {
		return "Monitoring recovery control unavailable"
	}
	return "Monitoring recovery control " + string(failure.Code)
}

func (failure *RecoveryControlError) Unwrap() error {
	if failure == nil {
		return nil
	}
	return failure.Cause
}

func RecoveryControlErrorCodeOf(err error) RecoveryControlErrorCode {
	var failure *RecoveryControlError
	if errors.As(err, &failure) {
		return failure.Code
	}
	return RecoveryControlErrorUnavailable
}

type ControlService struct {
	target ControlTarget
	alerts AlertReader
	proofs *controlProofSigner
	now    func() time.Time
}

func NewControlService(target ControlTarget, alerts AlertReader, proofKey []byte, now func() time.Time) (*ControlService, error) {
	if target == nil || alerts == nil {
		return nil, errors.New("Monitoring recovery control dependencies are incomplete")
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	proofs, err := newControlProofSigner(proofKey, now, 24*time.Hour)
	if err != nil {
		return nil, err
	}
	return &ControlService{target: target, alerts: alerts, proofs: proofs, now: now}, nil
}

func (service *ControlService) Execute(ctx context.Context, command RecoveryControlCommand) (RecoveryControlReceipt, error) {
	if service == nil || service.target == nil || service.alerts == nil || service.proofs == nil {
		return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorUnavailable, nil)
	}
	if err := command.Request.Validate(); err != nil {
		return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorInvalid, err)
	}
	if err := command.Credential.validate(); err != nil {
		return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorInvalid, err)
	}
	if err := monitoringcontract.ValidateControlIdempotencyKey(command.IdempotencyKey); err != nil || !alertFingerprintPattern.MatchString(command.AlertFingerprint) {
		return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorInvalid, err)
	}

	var evidence controlProofClaims
	proof := strings.TrimSpace(command.VerificationProof)
	if proof == "" {
		alerts, err := service.alerts.Active(ctx)
		if err != nil {
			return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorAlertUnavailable, err)
		}
		alert, found := recoveryAlert(alerts, command.AlertFingerprint, command.Request.Owner)
		if !found || (alert.State != AlertStateFiring && alert.State != AlertStateSuppressed) {
			return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorAlertNotActive, nil)
		}
		evidence = controlProofClaims{
			Version: controlProofVersion, Fingerprint: alert.Fingerprint, AlertName: alert.Name,
			Owner: command.Request.Owner, Control: command.Request.Control, AlertStartedAt: alert.StartedAt.UTC(),
		}
	} else {
		claims, err := service.proofs.verify(proof)
		if err != nil {
			return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorInvalid, err)
		}
		if err = claims.matches(command); err != nil {
			return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorInvalid, err)
		}
		evidence = claims
	}

	receipt, err := service.target.Execute(ctx, command.Request, command.Credential, command.IdempotencyKey)
	if err != nil {
		return RecoveryControlReceipt{}, err
	}
	if err := receipt.ValidateFor(command.Request); err != nil {
		return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorUnavailable, err)
	}
	if proof != "" && evidence.OperationID != receipt.OperationID {
		return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorInvalid, errors.New("Monitoring control proof operation does not match replay"))
	}
	if proof == "" {
		evidence.OperationID = receipt.OperationID
		evidence.RequestDigest = digestJSON(command.Request)
		evidence.IdempotencyDigest = digestText(command.IdempotencyKey)
		evidence.WorkspaceDigest = digestText(command.Credential.WorkspaceID)
		evidence.IssuedAt = service.now().UTC()
		evidence.ExpiresAt = evidence.IssuedAt.Add(service.proofs.ttl)
		proof, err = service.proofs.sign(evidence)
		if err != nil {
			return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorUnavailable, err)
		}
	}

	now := service.now().UTC()
	alertEvidence := ControlAlertVerification{
		Fingerprint: evidence.Fingerprint, Name: evidence.AlertName, State: AlertStateUnknown,
		Availability: SignalUnknown, StartedAt: evidence.AlertStartedAt, ObservedAt: now,
	}
	alerts, alertErr := service.alerts.Active(ctx)
	if alertErr == nil {
		alertEvidence.Availability = SignalAvailable
		if alert, found := recoveryAlert(alerts, evidence.Fingerprint, evidence.Owner); found {
			if alert.Name != evidence.AlertName || !alert.StartedAt.Equal(evidence.AlertStartedAt) {
				return RecoveryControlReceipt{}, recoveryControlError(RecoveryControlErrorUnavailable, errors.New("Monitoring alert evidence changed identity"))
			}
			alertEvidence.State = alert.State
		} else {
			alertEvidence.State = AlertStateResolved
		}
	}
	verification := RecoveryControlVerification{
		Status: RecoveryControlPending, Source: *receipt.Verification, Alert: alertEvidence, ObservedAt: now,
	}
	if receipt.Verification.Status == monitoringcontract.ControlVerificationFailed || receipt.Verification.QueueState == monitoringcontract.ControlQueueNotConverging {
		verification.Status = RecoveryControlFailed
	} else if receipt.Verification.Status == monitoringcontract.ControlVerificationVerified && alertEvidence.Availability == SignalAvailable && alertEvidence.State == AlertStateResolved {
		verification.Status = RecoveryControlVerified
	}
	return RecoveryControlReceipt{Control: receipt, Verification: verification, VerificationProof: proof}, nil
}

func recoveryAlert(alerts []AlertView, fingerprint, owner string) (AlertView, bool) {
	for _, alert := range alerts {
		if alert.Fingerprint == fingerprint && alert.Owner == owner {
			return alert, true
		}
	}
	return AlertView{}, false
}

func recoveryControlError(code RecoveryControlErrorCode, cause error) error {
	return &RecoveryControlError{Code: code, Cause: cause}
}

type controlProofSigner struct {
	key []byte
	now func() time.Time
	ttl time.Duration
}

type controlProofClaims struct {
	Version           string    `json:"version"`
	Fingerprint       string    `json:"fingerprint"`
	AlertName         string    `json:"alert_name"`
	Owner             string    `json:"owner"`
	Control           string    `json:"control"`
	OperationID       string    `json:"operation_id"`
	RequestDigest     string    `json:"request_digest"`
	IdempotencyDigest string    `json:"idempotency_digest"`
	WorkspaceDigest   string    `json:"workspace_digest"`
	AlertStartedAt    time.Time `json:"alert_started_at"`
	IssuedAt          time.Time `json:"issued_at"`
	ExpiresAt         time.Time `json:"expires_at"`
}

func newControlProofSigner(key []byte, now func() time.Time, ttl time.Duration) (*controlProofSigner, error) {
	key = bytes.Clone(bytes.TrimSpace(key))
	if len(key) < 32 || len(key) > 4096 {
		return nil, errors.New("Monitoring control verification key must contain 32..4096 bytes")
	}
	if now == nil || ttl < time.Minute || ttl > 7*24*time.Hour {
		return nil, errors.New("Monitoring control verification signer configuration is invalid")
	}
	return &controlProofSigner{key: key, now: now, ttl: ttl}, nil
}

func (signer *controlProofSigner) sign(claims controlProofClaims) (string, error) {
	payload, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, signer.key)
	_, _ = mac.Write(payload)
	return base64.RawURLEncoding.EncodeToString(payload) + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), nil
}

func (signer *controlProofSigner) verify(token string) (controlProofClaims, error) {
	var claims controlProofClaims
	if len(token) > 8192 || strings.Count(token, ".") != 1 {
		return claims, errors.New("Monitoring control verification proof is invalid")
	}
	parts := strings.SplitN(token, ".", 2)
	payload, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return claims, errors.New("Monitoring control verification proof is invalid")
	}
	presented, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return claims, errors.New("Monitoring control verification proof is invalid")
	}
	mac := hmac.New(sha256.New, signer.key)
	_, _ = mac.Write(payload)
	if !hmac.Equal(presented, mac.Sum(nil)) {
		return claims, errors.New("Monitoring control verification proof is invalid")
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&claims); err != nil || decoder.Decode(&struct{}{}) != io.EOF || claims.validate(signer.now().UTC()) != nil {
		return controlProofClaims{}, errors.New("Monitoring control verification proof is invalid")
	}
	return claims, nil
}

func (claims controlProofClaims) validate(now time.Time) error {
	if claims.Version != controlProofVersion || !alertFingerprintPattern.MatchString(claims.Fingerprint) || !controlStableKey.MatchString(claims.Owner) || !controlStableKey.MatchString(claims.Control) ||
		!controlReferencePattern(claims.OperationID) || len(claims.AlertName) == 0 || len(claims.AlertName) > 128 || strings.IndexFunc(claims.AlertName, unicode.IsControl) >= 0 ||
		len(claims.RequestDigest) != 64 || len(claims.IdempotencyDigest) != 64 || len(claims.WorkspaceDigest) != 64 || claims.AlertStartedAt.IsZero() || claims.IssuedAt.IsZero() || claims.ExpiresAt.IsZero() ||
		claims.ExpiresAt.Before(now) || claims.IssuedAt.After(now.Add(time.Minute)) || claims.ExpiresAt.Sub(claims.IssuedAt) > 7*24*time.Hour {
		return errors.New("Monitoring control verification proof claims are invalid")
	}
	return nil
}

func (claims controlProofClaims) matches(command RecoveryControlCommand) error {
	if claims.Fingerprint != command.AlertFingerprint || claims.Owner != command.Request.Owner || claims.Control != command.Request.Control ||
		claims.RequestDigest != digestJSON(command.Request) || claims.IdempotencyDigest != digestText(command.IdempotencyKey) || claims.WorkspaceDigest != digestText(command.Credential.WorkspaceID) {
		return errors.New("Monitoring control verification proof does not match request")
	}
	return nil
}

func digestJSON(value any) string {
	payload, _ := json.Marshal(value)
	digest := sha256.Sum256(payload)
	return hex.EncodeToString(digest[:])
}

func digestText(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func controlReferencePattern(value string) bool {
	return value != "" && len(value) <= 256 && strings.IndexFunc(value, unicode.IsControl) < 0
}
