package monitoring

import (
	"time"

	monitoringcontract "github.com/domainry/domainry-monitoring-sdk/contract"
)

type TraceStatus string

const (
	TraceStatusOK      TraceStatus = "ok"
	TraceStatusError   TraceStatus = "error"
	TraceStatusUnknown TraceStatus = "unknown"
)

// TraceSearch is the bounded product filter accepted by Domainry Monitor. It
// intentionally cannot carry arbitrary TraceQL.
type TraceSearch struct {
	Start           time.Time
	End             time.Time
	Limit           int
	Service         string
	Owner           string
	Module          string
	Status          TraceStatus
	SpanKind        string
	ExecutionID     string
	Model           string
	Tool            string
	MinimumDuration time.Duration
	MaximumDuration time.Duration
}

type TraceSummary struct {
	TraceID          string      `json:"trace_id"`
	RootService      string      `json:"root_service"`
	RootName         string      `json:"root_name"`
	Owner            string      `json:"owner,omitempty"`
	Module           string      `json:"module,omitempty"`
	OwnerExecutionID string      `json:"owner_execution_id,omitempty"`
	StartedAt        time.Time   `json:"started_at"`
	DurationMillis   float64     `json:"duration_ms"`
	DurationKnown    bool        `json:"duration_known"`
	Status           TraceStatus `json:"status"`
	GrafanaURL       string      `json:"grafana_url,omitempty"`
}

type TraceSearchResult struct {
	Traces         []TraceSummary `json:"traces"`
	InspectedBytes int64          `json:"inspected_bytes"`
	InspectedTrace int64          `json:"inspected_traces"`
	InspectedKnown bool           `json:"inspected_traces_known"`
}

type ExecutionTrace struct {
	TraceID             string          `json:"trace_id"`
	RootSpanID          string          `json:"root_span_id"`
	RootService         string          `json:"root_service"`
	RootName            string          `json:"root_name"`
	StartedAt           time.Time       `json:"started_at"`
	EndedAt             time.Time       `json:"ended_at"`
	DurationMillis      float64         `json:"duration_ms"`
	Status              TraceStatus     `json:"status"`
	Spans               []ExecutionSpan `json:"spans"`
	CriticalPathSpanIDs []string        `json:"critical_path_span_ids"`
	LinkedExecutions    []ExecutionLink `json:"linked_executions"`
}

type ExecutionSpan struct {
	SpanID            string                                 `json:"span_id"`
	ParentSpanID      string                                 `json:"parent_span_id,omitempty"`
	Service           string                                 `json:"service"`
	Owner             string                                 `json:"owner,omitempty"`
	Module            string                                 `json:"module,omitempty"`
	Name              string                                 `json:"name"`
	Kind              string                                 `json:"kind"`
	Status            TraceStatus                            `json:"status"`
	StartedAt         time.Time                              `json:"started_at"`
	StartOffsetMillis float64                                `json:"start_offset_ms"`
	DurationMillis    float64                                `json:"duration_ms"`
	Attributes        map[string]any                         `json:"attributes"`
	DetailSelector    *monitoringcontract.TraceDetailRequest `json:"detail_selector,omitempty"`
}

type ExecutionLink struct {
	SourceSpanID string `json:"source_span_id"`
	TraceID      string `json:"trace_id"`
	SpanID       string `json:"span_id,omitempty"`
	ExecutionID  string `json:"execution_id,omitempty"`
}
