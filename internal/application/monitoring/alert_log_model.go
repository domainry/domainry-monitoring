package monitoring

import "time"

type AlertState string

const (
	AlertStateFiring     AlertState = "firing"
	AlertStateSuppressed AlertState = "suppressed"
	AlertStateResolved   AlertState = "resolved"
)

type AlertView struct {
	Fingerprint  string            `json:"fingerprint"`
	Name         string            `json:"name"`
	State        AlertState        `json:"state"`
	Severity     string            `json:"severity"`
	Owner        string            `json:"owner"`
	Service      string            `json:"service,omitempty"`
	Summary      string            `json:"summary"`
	Description  string            `json:"description"`
	RunbookURL   string            `json:"runbook_url"`
	DashboardURL string            `json:"dashboard_url"`
	StartedAt    time.Time         `json:"started_at"`
	EndedAt      time.Time         `json:"ended_at,omitempty,omitzero"`
	Labels       map[string]string `json:"labels"`
}

type TraceLog struct {
	Timestamp time.Time         `json:"timestamp"`
	Service   string            `json:"service"`
	Line      string            `json:"line"`
	Labels    map[string]string `json:"labels"`
}
