export type Availability = "available" | "unknown" | "stale" | "not_configured"
export type Severity = "normal" | "warning" | "critical" | "unknown"
export type TraceStatus = "ok" | "error" | "unknown"
export type QueueState = "converging" | "stable" | "growing" | "not_converging" | "unknown"

export interface CapacityEvidence {
  key: string
  owner: string
  service?: string
  module?: string
  resource_kind: string
  availability: Availability
  observed_at?: string
  current?: number
  limit?: number
  headroom?: number
  utilization_ratio?: number
  arrival_rate?: number
  completion_rate?: number
  backlog?: number
  oldest_age_seconds?: number
  wait_rate?: number
  wait_time_rate_seconds?: number
  growth_rate?: number
  drain_eta_seconds?: number
  exhaustion_eta_seconds?: number
}

export interface CapacityTrendPoint {
  observed_at: string
  current?: number
  limit?: number
  headroom?: number
  utilization_ratio?: number
}

export interface CapacityDailyItem {
  key: string
  owner: string
  service?: string
  module?: string
  resource_kind: string
  unit?: string
  availability: Availability
  trend: "rising" | "stable" | "falling" | "unknown"
  sample_count: number
  expected_sample_count: number
  coverage_ratio: number
  current?: number
  limit?: number
  peak_current?: number
  change?: number
  growth_per_hour?: number
  exhaustion_eta_seconds?: number
  exhaustion_at?: string
  points: CapacityTrendPoint[]
}

export interface CapacityDailyReport {
  generated_at: string
  window_start: string
  window_end: string
  step_seconds: number
  availability: Availability
  rising_count: number
  unknown_count: number
  predicted_exhaustion_count: number
  items: CapacityDailyItem[]
}

export interface OwnerSummary {
  key: string
  owner: string
  service?: string
  module?: string
  severity: Severity
  capacity_count: number
  queue_count: number
  control_count: number
  available_count: number
}

export interface OwnerInventory {
  generated_at: string
  items: OwnerSummary[]
}

export interface ControlEvidence {
  key: string
  owner: string
  service?: string
  module?: string
  label: string
  effect: "write"
  risk: "low" | "medium" | "high"
  permission: string
  observed_at?: string
  availability: Availability
}

export interface ControlInventory {
  generated_at: string
  availability: Availability
  execution_enabled: boolean
  controls: ControlEvidence[]
}

export interface RecoveryControlInput {
  resource_type: string
  resource_id: string
  reason: string
  reference?: string
  expected_revision?: number
  alert_fingerprint: string
  verification_proof?: string
}

export interface ControlVerificationEvidence {
  status: "pending" | "verified" | "failed"
  resource_state: string
  revision?: number
  queue_key?: string
  queue_state?: "pending" | "converged" | "not_converging"
  observed_at: string
}

export interface ControlReceipt {
  contract_version: string
  owner: string
  control: string
  resource_type?: string
  resource_id?: string
  operation_id: string
  outcome: string
  resource_state?: string
  revision?: number
  replayed: boolean
  executed_at: string
  verification: ControlVerificationEvidence
}

export interface AlertVerificationEvidence {
  fingerprint: string
  name: string
  state: "firing" | "suppressed" | "resolved" | "unknown"
  availability: Availability
  started_at: string
  observed_at: string
}

export interface RecoveryControlReceipt {
  control: ControlReceipt
  verification: {
    status: "pending" | "verified" | "failed"
    source: ControlVerificationEvidence
    alert: AlertVerificationEvidence
    observed_at: string
  }
  verification_proof: string
}

export interface QueueEvidence {
  key: string
  owner: string
  service?: string
  module?: string
  availability: Availability
  observed_at?: string
  depth?: number
  oldest_age_seconds?: number
  arrival_rate?: number
  completion_rate?: number
  drain_eta_seconds?: number
  state: QueueState
}

export interface QueueSnapshot {
  generated_at: string
  queues: QueueEvidence[]
}

export interface PipelineSnapshot {
  generated_at: string
  signals: PipelineSignal[]
}

export interface Diagnosis {
  code: string
  severity: Severity
  conclusion: string
  root_cause: string
  impact: string
  evidence: CapacityEvidence
  runbook: string
}

export interface AlertView {
  fingerprint: string
  name: string
  state: "firing" | "suppressed" | "resolved"
  severity: string
  owner: string
  service?: string
  summary: string
  description: string
  runbook_url: string
  dashboard_url: string
  started_at: string
  ended_at?: string
  labels: Record<string, string>
}

export interface IncidentIdentity {
  fingerprint: string
  alert_name: string
  owner: string
  service?: string
  started_at: string
}

export interface IncidentNote {
  id: string
  body: string
  created_by: string
  created_at: string
}

export interface IncidentRecord {
  id: string
  identity: IncidentIdentity
  state: AlertView["state"]
  acknowledged: boolean
  acknowledged_by?: string
  acknowledged_at?: string
  acknowledgement_note?: string
  notes: IncidentNote[]
  created_at: string
  updated_at: string
}

export interface MaintenanceScope {
  owner: string
  service?: string
  alert_name?: string
}

export interface MaintenanceWindow {
  id: string
  scope: MaintenanceScope
  starts_at: string
  ends_at: string
  reason: string
  reference?: string
  silence_id?: string
  status: "provisioning" | "scheduled" | "active" | "expired" | "cancelled"
  created_by: string
  created_at: string
  cancelled_by?: string
  cancelled_at?: string
}

export interface AlertCenter {
  alerts: AlertView[]
  management_enabled: boolean
  incidents: IncidentRecord[]
  maintenance_windows: MaintenanceWindow[]
}

export interface PipelineSignal {
  key: "targets" | "metrics" | "traces" | "logs" | "alerts"
  label: string
  availability: Availability
  detail: string
  observed_at?: string
}

export interface Overview {
  generated_at: string
  severity: Severity
  conclusion: string
  root_cause: string
  impact: string
  capacities: Diagnosis[]
  queues: QueueEvidence[]
  active_alerts: AlertView[]
  failed_traces: TraceSummary[]
  pipeline: PipelineSignal[]
}

export interface TraceSummary {
  trace_id: string
  root_service: string
  root_name: string
  owner?: string
  module?: string
  owner_execution_id?: string
  started_at: string
  duration_ms: number
  duration_known: boolean
  status: TraceStatus
  grafana_url?: string
}

export interface TraceSearchResult {
  traces: TraceSummary[]
  inspected_bytes: number
  inspected_traces: number
  inspected_traces_known: boolean
}

export interface TraceFilters {
  window: "15m" | "1h" | "6h" | "24h"
  service: string
  owner: string
  status: "" | TraceStatus
  min_duration_ms: string
  limit: number
}
