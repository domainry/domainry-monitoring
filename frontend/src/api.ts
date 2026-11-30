import type {
  AlertView,
  ControlInventory,
  Diagnosis,
  OwnerInventory,
  Overview,
  PipelineSnapshot,
  QueueSnapshot,
  RecoveryControlInput,
  RecoveryControlReceipt,
  TraceFilters,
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

export function readCapacity(signal?: AbortSignal) {
  return request<{ generated_at: string; diagnoses: Diagnosis[] }>("/api/monitoring/v2/capacities", signal)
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
  return request<{ alerts: AlertView[] }>("/api/monitoring/v2/alerts", signal)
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
