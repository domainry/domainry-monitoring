package monitoring

import "time"

// TraceLink is the safe product projection for opening a trace in Grafana.
// The browser receives a complete server-generated URL and never constructs
// datasource or query state itself.
type TraceLink struct {
	TraceID          string    `json:"trace_id"`
	StartedAt        time.Time `json:"started_at,omitempty,omitzero"`
	EndedAt          time.Time `json:"ended_at,omitempty,omitzero"`
	GrafanaURL       string    `json:"grafana_url"`
	Owner            string    `json:"owner,omitempty"`
	Service          string    `json:"service,omitempty"`
	Module           string    `json:"module,omitempty"`
	OwnerExecutionID string    `json:"owner_execution_id,omitempty"`
	OwnerDetailURL   string    `json:"owner_detail_url,omitempty"`
}
