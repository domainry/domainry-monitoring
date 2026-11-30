import type { Availability, Severity, TraceStatus } from "./types"

export const availabilityLabel: Record<Availability, string> = {
  available: "证据可用",
  unknown: "状态未知",
  stale: "证据过期",
  not_configured: "未配置",
}

export const severityLabel: Record<Severity, string> = {
  normal: "正常",
  warning: "预警",
  critical: "严重",
  unknown: "未知",
}

export const traceStatusLabel: Record<TraceStatus, string> = {
  ok: "成功",
  error: "失败",
  unknown: "未知",
}

export function formatDateTime(value?: string) {
  if (!value) return "未知"
  const date = new Date(value)
  if (!Number.isFinite(date.getTime())) return "未知"
  return new Intl.DateTimeFormat("zh-CN", {
    month: "2-digit", day: "2-digit", hour: "2-digit", minute: "2-digit", second: "2-digit",
    hour12: false,
  }).format(date)
}

export function formatDuration(milliseconds?: number) {
  if (milliseconds === undefined || !Number.isFinite(milliseconds)) return "未知"
  if (milliseconds < 1) return `${Math.max(milliseconds * 1000, 0).toFixed(0)}µs`
  if (milliseconds < 1000) return `${milliseconds.toFixed(milliseconds < 10 ? 2 : 1)}ms`
  if (milliseconds < 60_000) return `${(milliseconds / 1000).toFixed(2)}s`
  return `${Math.floor(milliseconds / 60_000)}m ${Math.round((milliseconds % 60_000) / 1000)}s`
}

export function formatSeconds(seconds?: number) {
  if (seconds === undefined || !Number.isFinite(seconds)) return "未知"
  if (seconds === 0) return "0s"
  return formatDuration(seconds * 1000)
}

export function formatNumber(value?: number) {
  if (value === undefined || !Number.isFinite(value)) return "未知"
  return new Intl.NumberFormat("zh-CN", { maximumFractionDigits: 2 }).format(value)
}

export function formatBytes(value: number) {
  if (!Number.isFinite(value) || value < 0) return "未知"
  if (value < 1024) return `${value.toFixed(0)} B`
  if (value < 1024 ** 2) return `${(value / 1024).toFixed(1)} KiB`
  if (value < 1024 ** 3) return `${(value / 1024 ** 2).toFixed(1)} MiB`
  return `${(value / 1024 ** 3).toFixed(1)} GiB`
}

export function toneForStatus(status: TraceStatus | Severity | Availability): string {
  if (status === "ok" || status === "normal" || status === "available") return "normal"
  if (status === "warning") return "warning"
  if (status === "error" || status === "critical") return "critical"
  return "unknown"
}
