import type {
  AlertCenter,
  CapacityDailyReport,
  ControlInventory,
  Diagnosis,
  DiagnosisSummary,
  OwnerInventory,
  Overview,
  PipelineSnapshot,
  QueueSnapshot,
  RecoveryControlInput,
  RecoveryControlReceipt,
  TraceFilters,
  TraceComparison,
  ExecutionTimeline,
  TraceCurationSnapshot,
  TraceFeedback,
  EvaluationCase,
  TraceSearchResult,
} from "./types"

export class MonitorAPIError extends Error {
  readonly code: string
  readonly status: number

  constructor(message: string, code: string, status: number) {
    super(message)
    this.name = "MonitorAPIError"
    this.code = code
    this.status = status
  }
}

async function request<T>(path: string, signal?: AbortSignal): Promise<T> {
  const response = await fetch(path, {
    headers: { Accept: "application/json" },
    credentials: "same-origin",
    signal,
  })
  if (!response.ok) {
    let code = "monitor.unavailable"
    try {
      const body = await response.json() as { code?: string }
      if (typeof body.code === "string" && body.code) code = body.code
    } catch {
      // The stable fallback intentionally hides raw proxy/backend responses.
    }
    throw new MonitorAPIError(`监控数据读取失败（HTTP ${response.status}）`, code, response.status)
  }
  return response.json() as Promise<T>
}

export function readOverview(signal?: AbortSignal) {
  return request<Overview>("/api/monitoring/v2/overview", signal)
}

export async function generateDiagnosisSummary(): Promise<DiagnosisSummary> {
  const response = await fetch("/api/monitoring/v2/diagnosis-summary", {
    method: "POST",
    headers: { Accept: "application/json" },
    credentials: "same-origin",
  })
  if (!response.ok) {
    let code = "monitoring.diagnosis_inference_unavailable"
    try {
      const body = await response.json() as { code?: string }
      if (body.code) code = body.code
    } catch {
      // Never render an arbitrary provider or proxy response.
    }
    throw new MonitorAPIError(`AI 诊断摘要生成失败（HTTP ${response.status}）`, code, response.status)
  }
  return response.json() as Promise<DiagnosisSummary>
}

export function readCapacity(signal?: AbortSignal) {
  return request<{ generated_at: string; diagnoses: Diagnosis[] }>("/api/monitoring/v2/capacities", signal)
}

export function readCapacityReport(signal?: AbortSignal) {
  return request<CapacityDailyReport>("/api/monitoring/v2/capacity-report", signal)
}

export function readServices(signal?: AbortSignal) {
  return request<OwnerInventory>("/api/monitoring/v2/services", signal)
}

export function readControls(signal?: AbortSignal) {
  return request<ControlInventory>("/api/monitoring/v2/controls", signal)
}

export async function executeControl(owner: string, control: string, input: RecoveryControlInput, idempotencyKey: string): Promise<RecoveryControlReceipt> {
  const response = await fetch(`/api/monitoring/v2/controls/${encodeURIComponent(owner)}/${encodeURIComponent(control)}`, {
    method: "POST",
    headers: {
      Accept: "application/json",
      "Content-Type": "application/json",
      "Idempotency-Key": idempotencyKey,
    },
    credentials: "same-origin",
    body: JSON.stringify(input),
  })
  if (!response.ok) {
    let code = "monitoring.control_unavailable"
    try {
      const body = await response.json() as { code?: string }
      if (typeof body.code === "string" && body.code) code = body.code
    } catch {
      // Do not expose arbitrary target responses to the operator UI.
    }
    throw new MonitorAPIError(`恢复控制请求失败（HTTP ${response.status}）`, code, response.status)
  }
  return response.json() as Promise<RecoveryControlReceipt>
}

export function readQueues(signal?: AbortSignal) {
  return request<QueueSnapshot>("/api/monitoring/v2/queues", signal)
}

export function readAlerts(signal?: AbortSignal) {
  return request<AlertCenter>("/api/monitoring/v2/alerts", signal)
}

async function mutateOperatorState<T>(path: string, method: "POST" | "DELETE", body: unknown, idempotencyKey: string): Promise<T> {
  const response = await fetch(path, {
    method,
    headers: { Accept: "application/json", "Content-Type": "application/json", "Idempotency-Key": idempotencyKey },
    credentials: "same-origin",
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!response.ok) {
    let code = "monitoring.operator_state_unavailable"
    try {
      const value = await response.json() as { code?: string }
      if (value.code) code = value.code
    } catch {
      // Keep backend and proxy response bodies out of the operator UI.
    }
    throw new MonitorAPIError(`告警处置请求失败（HTTP ${response.status}）`, code, response.status)
  }
  return response.json() as Promise<T>
}

export function acknowledgeIncident(identity: import("./types").IncidentIdentity, note: string, key: string) {
  return mutateOperatorState<import("./types").IncidentRecord>("/api/monitoring/v2/incidents/acknowledgements", "POST", { identity, note }, key)
}

export function addIncidentNote(identity: import("./types").IncidentIdentity, body: string, key: string) {
  return mutateOperatorState<import("./types").IncidentRecord>("/api/monitoring/v2/incidents/notes", "POST", { identity, body }, key)
}

export function createMaintenanceWindow(input: { scope: import("./types").MaintenanceScope; starts_at: string; ends_at: string; reason: string; reference?: string }, key: string) {
  return mutateOperatorState<import("./types").MaintenanceWindow>("/api/monitoring/v2/maintenance-windows", "POST", input, key)
}

export function cancelMaintenanceWindow(id: string, key: string) {
  return mutateOperatorState<import("./types").MaintenanceWindow>(`/api/monitoring/v2/maintenance-windows/${encodeURIComponent(id)}`, "DELETE", undefined, key)
}

export function readPipeline(signal?: AbortSignal) {
  return request<PipelineSnapshot>("/api/monitoring/v2/pipeline", signal)
}

function windowMillis(window: TraceFilters["window"]): number {
  if (window === "15m") return 15 * 60_000
  if (window === "1h") return 60 * 60_000
  if (window === "6h") return 6 * 60 * 60_000
  return 24 * 60 * 60_000
}

export function searchTraces(filters: TraceFilters, signal?: AbortSignal) {
  const end = new Date()
  const start = new Date(end.getTime() - windowMillis(filters.window))
  const query = new URLSearchParams({
    start: start.toISOString(),
    end: end.toISOString(),
    limit: String(filters.limit),
  })
  const fields: Array<[string, string]> = [
    ["service", filters.service],
    ["owner", filters.owner],
    ["status", filters.status],
    ["min_duration_ms", filters.min_duration_ms],
  ]
  fields.forEach(([key, value]) => {
    const trimmed = value.trim()
    if (trimmed) query.set(key, trimmed)
  })
  return request<TraceSearchResult>(`/api/monitoring/v2/traces?${query}`, signal)
}

export function readTraceLink(traceID: string, signal?: AbortSignal) {
  return request<{ trace_id: string; grafana_url: string }>(`/api/monitoring/v2/traces/${encodeURIComponent(traceID)}/link`, signal)
}

export function compareTraces(left: string, right: string, signal?: AbortSignal) {
  const query = new URLSearchParams({ left, right })
  return request<TraceComparison>(`/api/monitoring/v2/traces/compare?${query}`, signal)
}

export function readExecutionTimeline(filters: TraceFilters, trace: { owner?: string; owner_execution_id?: string; thread_id?: string }, signal?: AbortSignal) {
  const end = new Date()
  const start = new Date(end.getTime() - windowMillis(filters.window))
  const query = new URLSearchParams({ start: start.toISOString(), end: end.toISOString(), limit: String(filters.limit) })
  if (trace.thread_id) query.set("thread_id", trace.thread_id)
  else {
    if (trace.owner) query.set("owner", trace.owner)
    if (trace.owner_execution_id) query.set("execution_id", trace.owner_execution_id)
  }
  return request<ExecutionTimeline>(`/api/monitoring/v2/executions?${query}`, signal)
}

export function readTraceCuration(signal?: AbortSignal) {
  return request<TraceCurationSnapshot>("/api/monitoring/v2/trace-curation", signal)
}

export function addTraceFeedback(traceID: string, rating: "positive" | "negative", note: string, key: string) {
  return mutateOperatorState<TraceFeedback>("/api/monitoring/v2/trace-feedback", "POST", { trace_id: traceID, rating, note }, key)
}

export function createEvaluationCase(traceID: string, reason: string, key: string) {
  return mutateOperatorState<EvaluationCase>("/api/monitoring/v2/evaluation-cases", "POST", { trace_id: traceID, reason }, key)
}
