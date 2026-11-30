import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react"
import {
  Activity, AlertTriangle, ArrowUpRight, BellRing, Boxes, CheckCircle2, ChevronRight,
  CircleGauge, DatabaseZap, ExternalLink, Gauge, GitBranch, HardDrive, LayoutDashboard,
  Columns3, FlaskConical, Menu, Network, RefreshCw, Search, ServerCog, ShieldAlert, Sparkles, ThumbsDown, ThumbsUp, TimerReset, Wrench, X,
} from "lucide-react"
import { acknowledgeIncident, addIncidentNote, addTraceFeedback, cancelMaintenanceWindow, compareTraces, createEvaluationCase, createMaintenanceWindow, executeControl, generateDiagnosisSummary, MonitorAPIError, readAlerts, readCapacity, readCapacityReport, readControls, readExecutionTimeline, readOverview, readPipeline, readQueues, readServices, readTraceCuration, readTraceLink, searchTraces } from "./api"
import {
  availabilityLabel, formatBytes, formatDateTime, formatDuration, formatNumber, formatSeconds,
  severityLabel, toneForStatus, traceStatusLabel,
} from "./format"
import type {
  AlertCenter, AlertView, CapacityDailyItem, CapacityDailyReport, CapacityEvidence, ControlEvidence, ControlInventory, Diagnosis, DiagnosisSummary, IncidentIdentity, OwnerInventory, Overview, PipelineSignal, PipelineSnapshot, QueueEvidence, QueueSnapshot,
  ExecutionTimeline, RecoveryControlInput, RecoveryControlReceipt, TraceComparison, TraceCurationSnapshot, TraceFilters, TraceSearchResult, TraceSummary,
} from "./types"
import { useResource, type ResourceState } from "./use-resource"

type RouteKey = "overview" | "capacity" | "queues" | "services" | "controls" | "alerts" | "traces" | "pipeline"

const routes: Array<{ key: RouteKey; label: string; description: string; icon: typeof Activity }> = [
  { key: "overview", label: "运维总览", description: "结论、根因与影响", icon: LayoutDashboard },
  { key: "capacity", label: "容量与余量", description: "当前、上限与 ETA", icon: Gauge },
  { key: "queues", label: "队列与积压", description: "流入、流出与排空", icon: GitBranch },
  { key: "services", label: "服务与 Owner", description: "收敛所有 Domainry 模块", icon: Boxes },
  { key: "controls", label: "恢复控制", description: "能力、风险与权限", icon: Wrench },
  { key: "alerts", label: "告警与 Runbook", description: "统一触发与处置证据", icon: BellRing },
  { key: "traces", label: "Trace 与日志", description: "Grafana Tempo 深入分析", icon: GitBranch },
  { key: "pipeline", label: "采集链路", description: "Metrics、Trace、Logs", icon: Network },
]

const pageTitles: Record<RouteKey, { kicker: string; title: string; description: string }> = {
  overview: { kicker: "Operations", title: "运维总览", description: "先看结论，再下钻容量、告警和 Trace 证据。" },
  capacity: { kicker: "Capacity", title: "容量与余量", description: "统一展示 current / limit / headroom、利用率和耗尽或排空时间。" },
  queues: { kicker: "Queues", title: "队列与积压", description: "统一展示 backlog、最老等待、流入/完成速率、收敛状态和排空时间。" },
  services: { kicker: "Owners", title: "服务与 Owner", description: "所有 Domainry 模块的观测统一收敛，但状态仍由 Owner 权威提供。" },
  controls: { kicker: "Recovery", title: "恢复控制", description: "从活跃告警发起 Owner 控制，并联合验证权威状态、队列收敛和告警恢复。" },
  alerts: { kicker: "Incidents", title: "告警与 Runbook", description: "告警规则、通知和恢复证据由 Monitor 统一拥有。" },
  traces: { kicker: "Tracing", title: "Trace 与日志", description: "Monitor 给出业务诊断入口，完整树、瀑布和 Span 详情复用 Grafana Tempo。" },
  pipeline: { kicker: "Telemetry", title: "监控采集链路", description: "监控系统也必须可观测；缺测、过期和未配置不能伪装成健康。" },
}

function routeFromPath(pathname: string): RouteKey {
  const segment = pathname.replace(/^\/+|\/+$/g, "").split("/").pop()
  return routes.some((route) => route.key === segment) ? segment as RouteKey : "overview"
}

type RouteFilters = Record<string, string | undefined>

function monitorHref(route: RouteKey, filters: RouteFilters = {}) {
  const pathname = route === "overview" ? "/monitor" : `/monitor/${route}`
  const query = new URLSearchParams()
  Object.entries(filters).forEach(([key, value]) => {
    const bounded = value?.trim()
    if (bounded) query.set(key, bounded)
  })
  const encoded = query.toString()
  return encoded ? `${pathname}?${encoded}` : pathname
}

function navigate(route: RouteKey, filters: RouteFilters = {}) {
  window.history.pushState({}, "", monitorHref(route, filters))
  window.dispatchEvent(new PopStateEvent("popstate"))
}

function currentQuery(name: string) {
  return new URLSearchParams(window.location.search).get(name)?.trim() ?? ""
}

function MonitorLink({ route, filters, children, className }: { route: RouteKey; filters?: RouteFilters; children: ReactNode; className?: string }) {
  const href = monitorHref(route, filters)
  return <a href={href} className={className} onClick={(event) => { event.preventDefault(); navigate(route, filters) }}>{children}</a>
}

function ActiveFilter({ owner, onClear }: { owner: string; onClear: () => void }) {
  if (!owner) return null
  return <button className="active-filter" onClick={onClear}><span>Owner</span><strong>{owner}</strong><X /></button>
}

function AppShell({ route, children, refreshing, onRefresh, controlEnabled = false }: { route: RouteKey; children: ReactNode; refreshing: boolean; onRefresh: () => void; controlEnabled?: boolean }) {
  const [mobileOpen, setMobileOpen] = useState(false)
  const page = pageTitles[route]
  useEffect(() => setMobileOpen(false), [route])
  return (
    <div className="app-shell">
      <aside className={`rail ${mobileOpen ? "is-open" : ""}`} aria-label="Monitor 导航">
        <div className="rail-brand">
          <span className="brand-mark">M</span>
          <div><strong>Domainry Monitor</strong><small>local / enterprise</small></div>
          <button className="mobile-close icon-button" onClick={() => setMobileOpen(false)} aria-label="关闭导航"><X /></button>
        </div>
        <div className="environment-card">
          <span className="status-dot" data-tone="normal" />
          <div><strong>统一观测平面</strong><small>单实例 · Owner 权威证据</small></div>
        </div>
        <nav>
          <span className="nav-label">OPERATIONS</span>
          {routes.map((item) => {
            const Icon = item.icon
            return (
              <button key={item.key} className={`nav-item ${route === item.key ? "is-active" : ""}`} onClick={() => navigate(item.key)}>
                <Icon /><span><strong>{item.label}</strong><small>{item.description}</small></span>
              </button>
            )
          })}
        </nav>
        <div className="rail-footer">
          <span>Powered by</span>
          <strong>Prometheus · Tempo · Loki</strong>
          <small>Grafana 用于 Trace 与专家查询</small>
        </div>
      </aside>
      {mobileOpen ? <button className="rail-scrim" onClick={() => setMobileOpen(false)} aria-label="关闭导航遮罩" /> : null}
      <section className="workspace">
        <header className="masthead">
          <button className="mobile-menu icon-button" onClick={() => setMobileOpen(true)} aria-label="打开导航"><Menu /></button>
          <div className="page-identity"><span>{page.kicker}</span><strong>{page.title}</strong></div>
          <div className="masthead-actions">
            <span className={`readonly-badge ${controlEnabled ? "is-enabled" : ""}`}>{controlEnabled ? "CONTROL ENABLED" : "READ ONLY"}</span>
            <a className="secondary-button expert-link" href="http://127.0.0.1:3300/explore" target="_blank" rel="noreferrer">Grafana 专家视图 <ExternalLink /></a>
            <button className="primary-button" onClick={onRefresh} disabled={refreshing}><RefreshCw className={refreshing ? "is-spinning" : ""} />刷新证据</button>
          </div>
        </header>
        <main className={`content route-${route}`}>
          <div className="page-heading"><div><span>{page.kicker}</span><h1>{page.title}</h1><p>{page.description}</p></div></div>
          {children}
        </main>
      </section>
    </div>
  )
}

function StateSurface<T>({ state, title, children, onRetry }: { state: ResourceState<T>; title: string; children: (value: T) => ReactNode; onRetry: () => void }) {
  if (state.kind === "loading" && state.value === undefined) {
    return <div className="state-surface is-loading" role="status"><span className="loading-ring" /><div><strong>正在读取{title}</strong><small>保留数据边界，不把缺测值填成 0。</small></div></div>
  }
  if (state.kind === "failed" && state.value === undefined) {
    const code = state.error instanceof MonitorAPIError ? state.error.code : "monitor.request_failed"
    return <div className="state-surface is-failed" role="alert"><ShieldAlert /><div><strong>{title}暂时不可用</strong><p>{state.error.message}</p><code>{code}</code></div><button className="secondary-button" onClick={onRetry}>重试</button></div>
  }
  const value = state.value
  if (value === undefined) return null
  return <>{state.kind === "failed" ? <InlineWarning error={state.error} onRetry={onRetry} /> : null}{children(value)}</>
}

function InlineWarning({ error, onRetry }: { error: Error; onRetry: () => void }) {
  const code = error instanceof MonitorAPIError ? error.code : "monitor.refresh_failed"
  return <div className="inline-warning" role="alert"><AlertTriangle /><span><strong>刷新失败，当前继续显示上一次证据。</strong><small>{code}</small></span><button onClick={onRetry}>重新读取</button></div>
}

function StatusPill({ tone, children }: { tone: string; children: ReactNode }) {
  return <span className="status-pill" data-tone={tone}><span className="status-dot" />{children}</span>
}

function OverviewPage({ state, reload }: { state: ResourceState<Overview>; reload: () => void }) {
  return <StateSurface state={state} title="运维总览" onRetry={reload}>{(value) => <OverviewContent value={value} />}</StateSurface>
}

function OverviewContent({ value }: { value: Overview }) {
  const [inference, setInference] = useState<DiagnosisSummary>()
  const [inferenceError, setInferenceError] = useState("")
  const [generating, setGenerating] = useState(false)
  const known = value.capacities.filter((item) => item.severity !== "unknown").length
  const alertCount = value.active_alerts.filter((alert) => alert.state === "firing").length
  const nearest = [...value.capacities].filter((item) => item.evidence.utilization_ratio !== undefined).sort((left, right) => (right.evidence.utilization_ratio ?? -1) - (left.evidence.utilization_ratio ?? -1))[0]
  async function generateInference() {
    setGenerating(true)
    setInferenceError("")
    try { setInference(await generateDiagnosisSummary()) }
    catch (error) { setInferenceError(error instanceof MonitorAPIError ? error.code : "monitoring.diagnosis_inference_unavailable") }
    finally { setGenerating(false) }
  }
  return <div className="overview-grid">
    <section className="diagnosis-hero" data-tone={value.severity}>
      <div className="diagnosis-icon">{value.severity === "normal" ? <CheckCircle2 /> : value.severity === "unknown" ? <CircleGauge /> : <AlertTriangle />}</div>
      <div className="diagnosis-copy"><span className="section-kicker">当前判断 · {formatDateTime(value.generated_at)}</span><h2>{value.conclusion}</h2><p>{value.root_cause}</p><div className="impact-line"><strong>影响</strong><span>{value.impact}</span></div></div>
      <dl className="diagnosis-stats">
        <div><dt>活跃告警</dt><dd>{alertCount}</dd><small>{alertCount === 0 ? "未发现 firing 告警" : "需要确认处置路径"}</small></div>
        <div><dt>可信容量边界</dt><dd>{known} / {value.capacities.length}</dd><small>只统计新鲜可用证据</small></div>
        <div><dt>最近容量边界</dt><dd>{nearest?.evidence.resource_kind ?? "未知"}</dd><small>{nearest?.evidence.utilization_ratio === undefined ? "暂无可证明利用率" : `利用率 ${(nearest.evidence.utilization_ratio * 100).toFixed(1)}%`}</small></div>
      </dl>
    </section>
    <section className="surface ai-diagnosis-section">
      <SectionHeader kicker="AI INFERENCE · OPTIONAL" title="诊断摘要" action={<button className="secondary-button" disabled={generating} onClick={() => void generateInference()}><Sparkles />{generating ? "生成中…" : inference?.availability === "available" ? "刷新摘要" : "生成 AI 摘要"}</button>} />
      {!inference && !inferenceError ? <div className="ai-diagnosis-empty"><Sparkles /><div><strong>确定性诊断是唯一权威结论</strong><p>AI 只会读取服务端整理的容量、队列、告警和采集链路证据；浏览器不能提交 prompt、日志或业务 payload。</p></div></div> : null}
      {inferenceError ? <div className="inline-warning" role="alert"><AlertTriangle /><span><strong>AI 摘要暂不可用，确定性诊断不受影响。</strong><small>{inferenceError}</small></span></div> : null}
      {inference?.availability === "not_configured" ? <div className="ai-diagnosis-empty"><CircleGauge /><div><strong>AI 摘要未配置</strong><p>Monitor 当前不会调用任何模型；上方确定性结论、容量和告警仍然完整可用。</p></div></div> : null}
      {inference?.availability === "unknown" ? <div className="ai-diagnosis-empty"><AlertTriangle /><div><strong>模型没有返回可验证摘要</strong><p>Monitor 已丢弃上游错误和不符合严格 JSON 合同的输出，不会用失败推断覆盖确定性结论。</p></div></div> : null}
      {inference?.availability === "available" ? <div className="ai-diagnosis-result"><div className="ai-inference-label"><StatusPill tone="unknown">AI 推断</StatusPill><span>{inference.model || "unknown model"} · {formatDateTime(inference.generated_at)}{inference.cached ? " · 5 分钟缓存" : ""}</span></div><p className="ai-summary-copy">{inference.summary}</p><div className="ai-evidence-columns"><div><strong>建议核查</strong>{inference.suggested_checks.length ? <ul>{inference.suggested_checks.map((item) => <li key={item}>{item}</li>)}</ul> : <p>没有额外建议。</p>}</div><div><strong>不确定项</strong>{inference.uncertainties.length ? <ul>{inference.uncertainties.map((item) => <li key={item}>{item}</li>)}</ul> : <p>模型未声明额外不确定项。</p>}</div></div><footer><span>{inference.disclaimer}</span><code>{inference.evidence_sha256?.slice(0, 12) || "no-evidence-hash"}</code></footer></div> : null}
    </section>
    <section className="surface capacity-summary-section">
      <SectionHeader kicker="Capacity" title="最需要关注的容量边界" action={<button className="text-button" onClick={() => navigate("capacity")}>查看全部 <ChevronRight /></button>} />
      {value.capacities.length === 0 ? <EmptyState title="还没有容量观测" description="Owner 接入 typed capacity 后会在这里显示 current / limit / headroom。" /> : <div className="capacity-strip">{value.capacities.slice(0, 4).map((item) => <CompactCapacity key={`${item.evidence.owner}:${item.evidence.key}`} diagnosis={item} />)}</div>}
    </section>
    <section className="surface overview-queues">
      <SectionHeader kicker="Queues" title="积压与收敛状态" action={<button className="text-button" onClick={() => navigate("queues")}>查看全部 <ChevronRight /></button>} />
      <QueueList queues={value.queues.slice(0, 5)} compact />
    </section>
    <section className="surface overview-alerts">
      <SectionHeader kicker="Alerts" title="活跃告警" action={<button className="text-button" onClick={() => navigate("alerts")}>告警中心 <ChevronRight /></button>} />
      {value.active_alerts.length === 0 ? <EmptyState compact title="没有活跃告警" description="Monitor 仍会持续检查采集链路与通知闭环。" /> : <AlertList alerts={value.active_alerts.slice(0, 5)} />}
    </section>
    <section className="surface overview-traces">
      <SectionHeader kicker="Evidence" title="最近失败或慢 Trace" action={<button className="text-button" onClick={() => navigate("traces")}>Trace 入口 <ChevronRight /></button>} />
      {value.failed_traces.length === 0 ? <EmptyState compact title="没有异常 Trace 样本" description="完整树与瀑布由 Grafana Tempo 提供。" /> : <TraceRows traces={value.failed_traces.slice(0, 5)} />}
    </section>
    <section className="surface overview-pipeline">
      <SectionHeader kicker="Telemetry" title="采集链路完整度" action={<button className="text-button" onClick={() => navigate("pipeline")}>检查链路 <ChevronRight /></button>} />
      <PipelineList signals={value.pipeline} />
    </section>
  </div>
}

function SectionHeader({ kicker, title, action }: { kicker: string; title: string; action?: ReactNode }) {
  return <header className="section-header"><div><span>{kicker}</span><h2>{title}</h2></div>{action}</header>
}

function CompactCapacity({ diagnosis }: { diagnosis: Diagnosis }) {
  const evidence = diagnosis.evidence
  const ratio = evidence.utilization_ratio
  return <article className="compact-capacity" data-tone={diagnosis.severity}>
    <header><div><span>{evidence.owner || "unknown owner"}</span><strong>{evidence.service ? `${evidence.service} · ` : ""}{evidence.resource_kind || evidence.key}</strong></div><StatusPill tone={diagnosis.severity}>{capacityStatusLabel(diagnosis)}</StatusPill></header>
    <div className="capacity-pair"><strong>{formatNumber(evidence.current)}</strong><span>/ {formatNumber(evidence.limit)}</span></div>
    <div className="utilization-track" data-tone={diagnosis.severity}><span style={{ width: `${Math.min(Math.max((ratio ?? 0) * 100, 0), 100)}%` }} /></div>
    <dl><div><dt>余量</dt><dd>{formatNumber(evidence.headroom)}</dd></div><div><dt>利用率</dt><dd>{ratio === undefined ? "未知" : `${(ratio * 100).toFixed(1)}%`}</dd></div><div><dt>触顶 / 排空</dt><dd>{formatSeconds(evidence.exhaustion_eta_seconds ?? evidence.drain_eta_seconds)}</dd></div></dl>
  </article>
}

function CapacityPage({ state, reload, reportState, reloadReport }: { state: ResourceState<{ generated_at: string; diagnoses: Diagnosis[] }>; reload: () => void; reportState: ResourceState<CapacityDailyReport>; reloadReport: () => void }) {
  const owner = currentQuery("owner")
  const key = currentQuery("key")
  return <StateSurface state={state} title="容量证据" onRetry={reload}>{(value) => {
    const diagnoses = value.diagnoses.filter((item) => (!owner || item.evidence.owner === owner) && (!key || item.evidence.key === key || item.evidence.key.startsWith(`${key}:`)))
    return <div className="capacity-page">
      <section className="capacity-intro surface"><div><span className="section-kicker">BOUNDARY CONTRACT</span><h2>所有容量必须回答“上限是多少、当前到了多少”</h2><p>未知、过期和未配置是三种不同状态；它们都不会被当作 0，也不会显示绿色。</p></div><div className="filter-stack"><ActiveFilter owner={owner} onClear={() => navigate("capacity")} /><div className="freshness-stamp"><TimerReset /><span><small>最近生成</small><strong>{formatDateTime(value.generated_at)}</strong></span></div></div></section>
      <CapacityDailySection state={reportState} reload={reloadReport} owner={owner} />
      {diagnoses.length === 0 ? <EmptyState title={owner ? `Owner ${owner} 暂无容量边界` : "还没有容量边界"} description={owner ? "Owner 页面互链已生效，但当前查询没有可用容量证据。" : "Runtime 和各 Module 注册 typed Provider 后会按 Owner 收敛到这里。"} action={owner ? <button className="secondary-button" onClick={() => navigate("services", { owner })}>返回 Owner 详情</button> : undefined} /> : <div className="capacity-cards">{diagnoses.map((item) => <CapacityCard key={`${item.evidence.owner}:${item.evidence.key}`} diagnosis={item} />)}</div>}
    </div>
  }}</StateSurface>
}

const capacityTrendLabel: Record<CapacityDailyItem["trend"], string> = { rising: "上升", stable: "稳定", falling: "下降", unknown: "未知" }

function capacityTrendTone(item: CapacityDailyItem) {
  if (item.availability !== "available" || item.trend === "unknown") return "unknown"
  if (item.exhaustion_eta_seconds !== undefined && item.exhaustion_eta_seconds <= 7 * 24 * 60 * 60) return "critical"
  if (item.trend === "rising") return "warning"
  return "normal"
}

function formatCapacityValue(value: number | undefined, unit?: string) {
  if (value === undefined) return "未知"
  if (unit === "bytes") return formatBytes(value)
  return `${formatNumber(value)}${unit ? ` ${unit}` : ""}`
}

function CapacitySparkline({ item }: { item: CapacityDailyItem }) {
  const values = item.points.filter((point) => point.current !== undefined)
  if (values.length < 2) return <span className="sparkline-empty">样本不足</span>
  const numeric = values.map((point) => point.current as number)
  const minimum = Math.min(...numeric)
  const maximum = Math.max(...numeric)
  const range = maximum - minimum || 1
  const width = 150
  const height = 38
  const path = numeric.map((value, index) => {
    const x = (index / Math.max(numeric.length - 1, 1)) * width
    const y = height - ((value - minimum) / range) * (height - 6) - 3
    return `${index === 0 ? "M" : "L"}${x.toFixed(2)},${y.toFixed(2)}`
  }).join(" ")
  return <svg className="capacity-sparkline" viewBox={`0 0 ${width} ${height}`} role="img" aria-label={`${item.owner} ${item.key} 24 小时趋势`} preserveAspectRatio="none"><path d={path} /></svg>
}

function CapacityDailySection({ state, reload, owner }: { state: ResourceState<CapacityDailyReport>; reload: () => void; owner: string }) {
  return <StateSurface state={state} title="24 小时容量日报" onRetry={reload}>{(report) => {
    const items = report.items.filter((item) => !owner || item.owner === owner)
    const risingCount = items.filter((item) => item.availability === "available" && item.trend === "rising").length
    const exhaustionCount = items.filter((item) => item.exhaustion_eta_seconds !== undefined).length
    const unknownCount = items.filter((item) => item.availability !== "available" || item.trend === "unknown").length
    return <section className="surface capacity-report"><SectionHeader kicker="24H CAPACITY REPORT" title={`${items.length} 项趋势证据`} action={<span className={`readonly-badge ${report.availability === "available" ? "is-enabled" : ""}`}>{availabilityLabel[report.availability]}</span>} />
      <div className="capacity-report-summary"><div><small>持续上升</small><strong>{report.availability === "available" ? risingCount : "未知"}</strong></div><div><small>可证明耗尽预测</small><strong>{report.availability === "available" ? exhaustionCount : "未知"}</strong></div><div><small>趋势未知</small><strong>{report.availability === "available" ? unknownCount : "未知"}</strong></div><div><small>窗口 / 粒度</small><strong>24h / {formatSeconds(report.step_seconds)}</strong></div><div><small>生成时间</small><strong>{formatDateTime(report.generated_at)}</strong></div></div>
      {items.length === 0 ? <EmptyState compact title="没有可用趋势样本" description="Prometheus 缺测时日报保持 unknown，不会用 0 补点或伪造增长率。" /> : <div className="capacity-trend-table"><div className="capacity-trend-head"><span>Owner / 容量</span><span>24h 趋势</span><span>当前 / 上限</span><span>变化 / 小时增长</span><span>预计耗尽</span><span>样本覆盖</span></div>{items.map((item) => <article className="capacity-trend-row" key={`${item.owner}:${item.service || item.module}:${item.key}`} data-tone={capacityTrendTone(item)}><div className="capacity-trend-owner"><span className="owner-avatar">{item.owner.slice(0, 2).toUpperCase()}</span><span><strong>{item.key}</strong><small>{item.owner} · {item.service || item.module || "unknown service"}</small></span></div><div className="capacity-trend-chart"><CapacitySparkline item={item} /><StatusPill tone={capacityTrendTone(item)}>{item.availability === "available" ? capacityTrendLabel[item.trend] : availabilityLabel[item.availability]}</StatusPill></div><span className="capacity-trend-value"><strong>{formatCapacityValue(item.current, item.unit)}</strong><small>/ {formatCapacityValue(item.limit, item.unit)}</small></span><span className="capacity-trend-value"><strong>{item.change === undefined ? "未知" : formatCapacityValue(item.change, item.unit)}</strong><small>{item.growth_per_hour === undefined ? "未知" : `${formatCapacityValue(item.growth_per_hour, item.unit)} /h`}</small></span><span className="capacity-trend-value"><strong>{formatSeconds(item.exhaustion_eta_seconds)}</strong><small>{item.exhaustion_at ? formatDateTime(item.exhaustion_at) : "无可证明预测"}</small></span><span className="capacity-trend-value"><strong>{item.sample_count} / {item.expected_sample_count}</strong><small>{(item.coverage_ratio * 100).toFixed(1)}%</small></span></article>)}</div>}
    </section>
  }}</StateSurface>
}

function capacityIcon(kind: string) {
  if (kind.includes("database") || kind.includes("pool")) return <DatabaseZap />
  if (kind.includes("storage") || kind.includes("disk")) return <HardDrive />
  if (kind.includes("queue")) return <GitBranch />
  return <Gauge />
}

function CapacityCard({ diagnosis }: { diagnosis: Diagnosis }) {
  const evidence = diagnosis.evidence
  const ratio = evidence.utilization_ratio
  return <article className="capacity-card" data-tone={diagnosis.severity}>
    <header><span className="capacity-icon">{capacityIcon(evidence.resource_kind)}</span><div><span>{evidence.owner || "unknown owner"} · {evidence.service || "unknown service"}</span><h2>{evidence.resource_kind || evidence.key}</h2></div><StatusPill tone={diagnosis.severity}>{capacityStatusLabel(diagnosis)}</StatusPill></header>
    <div className="capacity-main">
      <div><small>当前 / 上限</small><strong>{formatNumber(evidence.current)} <span>/ {formatNumber(evidence.limit)}</span></strong><p>{diagnosis.conclusion}</p></div>
      <div className="ratio-number"><small>利用率</small><strong>{ratio === undefined ? "未知" : `${(ratio * 100).toFixed(1)}%`}</strong></div>
    </div>
    <div className="utilization-track is-large" data-tone={diagnosis.severity}><span style={{ width: `${Math.min(Math.max((ratio ?? 0) * 100, 0), 100)}%` }} /></div>
    <dl className="capacity-evidence"><div><dt>剩余余量</dt><dd>{formatNumber(evidence.headroom)}</dd></div><div><dt>积压</dt><dd>{formatNumber(evidence.backlog)}</dd></div><div><dt>最老等待</dt><dd>{formatSeconds(evidence.oldest_age_seconds)}</dd></div><div><dt>等待次数速率</dt><dd>{evidence.wait_rate === undefined ? "未知" : `${formatNumber(evidence.wait_rate)} /s`}</dd></div><div><dt>等待耗时速率</dt><dd>{evidence.wait_time_rate_seconds === undefined ? "未知" : `${formatNumber(evidence.wait_time_rate_seconds)} s/s`}</dd></div><div><dt>容量增长速率</dt><dd>{evidence.growth_rate === undefined ? "未知" : `${formatBytes(evidence.growth_rate)} /s`}</dd></div><div><dt>预计排空</dt><dd>{formatSeconds(evidence.drain_eta_seconds)}</dd></div><div><dt>预计耗尽</dt><dd>{formatSeconds(evidence.exhaustion_eta_seconds)}</dd></div><div><dt>观测时间</dt><dd>{formatDateTime(evidence.observed_at)}</dd></div></dl>
    <footer><div><strong>根本原因</strong><p>{diagnosis.root_cause}</p></div><div><strong>可能影响</strong><p>{diagnosis.impact}</p></div><a href={`/${diagnosis.runbook.replace(/^\/+/, "")}`} target="_blank" rel="noreferrer">查看 Runbook <ArrowUpRight /></a></footer>
  </article>
}

const queueStateLabel: Record<QueueEvidence["state"], string> = {
  converging: "正在收敛",
  stable: "稳定",
  growing: "持续增长",
  not_converging: "无法收敛",
  unknown: "未知",
}

function queueTone(queue: QueueEvidence): string {
  if (queue.availability !== "available" || queue.state === "unknown") return "unknown"
  if (queue.state === "not_converging") return "critical"
  if (queue.state === "growing") return "warning"
  return "normal"
}

function formatRate(value?: number) {
  return value === undefined ? "未知" : `${formatNumber(value)} /s`
}

function QueueList({ queues, compact = false }: { queues: QueueEvidence[]; compact?: boolean }) {
  if (queues.length === 0) return <EmptyState compact title="当前没有队列观测" description="Owner 发布 typed queue 后会显示积压、流速和排空时间。" />
  return <div className={`queue-list ${compact ? "is-compact" : ""}`}>
    <div className="queue-head"><span>Owner / 队列</span><span>状态</span><span>积压</span><span>流入 / 完成</span><span>最老等待</span><span>预计排空</span><span>证据</span></div>
    {queues.map((queue) => <div className="queue-row" data-tone={queueTone(queue)} key={`${queue.owner}:${queue.service ?? queue.module}:${queue.key}`}>
      <span className="queue-owner"><span className="owner-avatar">{queue.owner.slice(0, 2).toUpperCase()}</span><span><strong>{queue.key}</strong><small>{queue.owner} · {queue.service ?? queue.module ?? "unknown service"}</small></span></span>
      <StatusPill tone={queueTone(queue)}>{queue.availability === "available" ? queueStateLabel[queue.state] : availabilityLabel[queue.availability]}</StatusPill>
      <strong className="mono-data queue-depth">{formatNumber(queue.depth)}</strong>
      <span className="queue-flow"><strong>{formatRate(queue.arrival_rate)}</strong><small>{formatRate(queue.completion_rate)}</small></span>
      <span className="mono-data">{formatSeconds(queue.oldest_age_seconds)}</span>
      <span className="mono-data">{formatSeconds(queue.drain_eta_seconds)}</span>
      <span className="queue-actions"><MonitorLink route="capacity" filters={{ owner: queue.owner }}>容量</MonitorLink><MonitorLink route="traces" filters={{ owner: queue.owner, service: queue.service }}>Trace</MonitorLink></span>
    </div>)}
  </div>
}

function QueuesPage({ state, reload }: { state: ResourceState<QueueSnapshot>; reload: () => void }) {
  const owner = currentQuery("owner")
  const key = currentQuery("key")
  return <StateSurface state={state} title="队列证据" onRetry={reload}>{(value) => {
    const queues = value.queues.filter((queue) => (!owner || queue.owner === owner) && (!key || queue.key === key))
    return <div className="queue-page">
      <section className="capacity-intro surface"><div><span className="section-kicker">FLOW CONTRACT</span><h2>积压必须同时回答“进来多快、完成多快、多久排空”</h2><p>无法收敛、缺测和未配置都会明确显示；没有速率证据时绝不伪造 ETA。</p></div><div className="filter-stack"><ActiveFilter owner={owner} onClear={() => navigate("queues")} /><div className="freshness-stamp"><TimerReset /><span><small>最近生成</small><strong>{formatDateTime(value.generated_at)}</strong></span></div></div></section>
      {queues.length === 0 ? <EmptyState title={owner ? `Owner ${owner} 暂无匹配队列` : "还没有队列观测"} description="检查 Owner Provider 是否发布 typed queue，或清除当前筛选条件。" /> : <section className="surface queue-table"><QueueList queues={queues} /></section>}
    </div>
  }}</StateSurface>
}

function ServicesPage({ state, reload }: { state: ResourceState<OwnerInventory>; reload: () => void }) {
  const owner = currentQuery("owner")
  return <StateSurface state={state} title="Owner 观测" onRetry={reload}>{(value) => {
    const items = value.items.filter((item) => !owner || item.owner === owner)
    return <section className="surface owner-table"><SectionHeader kicker="OWNER REGISTRY" title={owner ? `Owner 详情 · ${owner}` : "观测责任边界"} action={<ActiveFilter owner={owner} onClear={() => navigate("services")} />} /><div className="table-head"><span>Owner / Service</span><span>容量 / 队列 / 控制</span><span>最严重状态</span><span>观测完整度</span><span>证据互链</span></div>{items.map((item) => {
      const signalCount = item.capacity_count + item.queue_count + item.control_count
      return <div className="table-row" key={`${item.key}:${item.owner}`}><span className="owner-cell"><span className="owner-avatar">{item.owner.slice(0, 2).toUpperCase()}</span><span><strong>{item.owner}</strong><small>{item.service || item.module || item.key}</small></span></span><span className="mono-data">{item.capacity_count} / {item.queue_count} / {item.control_count}</span><span><StatusPill tone={item.severity}>{severityLabel[item.severity]}</StatusPill></span><span className="mono-data">{item.available_count} / {signalCount}</span><span className="owner-actions"><MonitorLink route="capacity" filters={{ owner: item.owner }}>容量</MonitorLink><MonitorLink route="queues" filters={{ owner: item.owner }}>队列</MonitorLink><MonitorLink route="controls" filters={{ owner: item.owner }}>控制</MonitorLink><MonitorLink route="alerts" filters={{ owner: item.owner }}>告警</MonitorLink><MonitorLink route="traces" filters={{ owner: item.owner, service: item.service }}>Trace</MonitorLink></span></div>
    })}{items.length === 0 ? <EmptyState title={owner ? `未找到 Owner ${owner}` : "还没有 Owner Provider"} description={owner ? "该 Owner 尚未通过 Provider Registry 返回观测证据。" : "Provider Registry 接入后，这里按 Owner 展示可用性和边界完整度。"} /> : null}</section>
  }}</StateSurface>
}

function controlRiskTone(risk: "low" | "medium" | "high") {
  if (risk === "high") return "critical"
  if (risk === "medium") return "warning"
  return "normal"
}

function controlActionKey(control: ControlEvidence) {
  return control.key.startsWith(`${control.owner}.`) ? control.key : `${control.owner}.${control.key}`
}

function recoveryTone(status: "pending" | "verified" | "failed") {
  if (status === "verified") return "normal"
  if (status === "failed") return "critical"
  return "warning"
}

function recoveryStatusLabel(status: "pending" | "verified" | "failed") {
  if (status === "verified") return "恢复已验证"
  if (status === "failed") return "恢复失败"
  return "等待收敛"
}

function queueVerificationLabel(state?: string) {
  if (state === "converged") return "队列已收敛"
  if (state === "not_converging") return "队列未收敛"
  if (state === "pending") return "队列处理中"
  return "没有队列证据"
}

function alertVerificationLabel(state: string) {
  if (state === "resolved") return "告警已恢复"
  if (state === "firing") return "告警仍在触发"
  if (state === "suppressed") return "告警仍被抑制"
  return "告警状态未知"
}

function RecoveryControlPanel({ control, alerts, alertsState, onClose }: {
  control: ControlEvidence
  alerts: AlertView[]
  alertsState: ResourceState<{ alerts: AlertView[] }>
  onClose: () => void
}) {
  const matchingAlerts = alerts.filter((alert) => alert.owner === control.owner && (alert.state === "firing" || alert.state === "suppressed"))
  const [input, setInput] = useState({
    resourceType: control.owner,
    resourceID: "",
    reason: "",
    reference: "",
    expectedRevision: "",
    alertFingerprint: matchingAlerts[0]?.fingerprint ?? "",
  })
  const [idempotencyKey, setIdempotencyKey] = useState("")
  const [receipt, setReceipt] = useState<RecoveryControlReceipt>()
  const [submitting, setSubmitting] = useState(false)
  const [failure, setFailure] = useState<Error>()
  const locked = receipt !== undefined
  const canSubmit = input.resourceType.trim() !== "" && input.resourceID.trim() !== "" && input.reason.trim() !== "" && input.alertFingerprint !== "" && !submitting

  const run = async () => {
    if (!canSubmit) return
    const key = idempotencyKey || `monitor-control-${crypto.randomUUID()}`
    const payload: RecoveryControlInput = {
      resource_type: input.resourceType.trim(),
      resource_id: input.resourceID.trim(),
      reason: input.reason.trim(),
      alert_fingerprint: input.alertFingerprint,
    }
    const reference = input.reference.trim()
    if (reference) payload.reference = reference
    if (input.expectedRevision.trim() !== "") payload.expected_revision = Number(input.expectedRevision)
    if (receipt?.verification_proof) payload.verification_proof = receipt.verification_proof
    setSubmitting(true)
    setFailure(undefined)
    try {
      const next = await executeControl(control.owner, controlActionKey(control), payload, key)
      setIdempotencyKey(key)
      setReceipt(next)
    } catch (cause) {
      setFailure(cause instanceof Error ? cause : new Error("恢复控制请求失败"))
    } finally {
      setSubmitting(false)
    }
  }

  const reset = () => {
    setReceipt(undefined)
    setIdempotencyKey("")
    setFailure(undefined)
  }

  return <section className="surface recovery-workbench">
    <header className="recovery-workbench-header">
      <div><span className="section-kicker">RECOVERY RUN · {control.owner}</span><h2>{controlActionKey(control)}</h2><p>{control.label} · {control.permission}</p></div>
      <button className="secondary-button" onClick={onClose}>关闭</button>
    </header>
    <div className="recovery-layout">
      <div className="recovery-form">
        <label><span>活跃告警</span><select disabled={locked} value={input.alertFingerprint} onChange={(event) => setInput({ ...input, alertFingerprint: event.target.value })}>
          <option value="">选择同 Owner 的告警</option>
          {matchingAlerts.map((alert) => <option key={alert.fingerprint} value={alert.fingerprint}>{alert.summary || alert.name}</option>)}
        </select></label>
        <label><span>资源类型</span><input disabled={locked} value={input.resourceType} maxLength={64} onChange={(event) => setInput({ ...input, resourceType: event.target.value })} /></label>
        <label><span>资源 ID</span><input disabled={locked} value={input.resourceID} maxLength={256} placeholder="Owner 权威资源标识" onChange={(event) => setInput({ ...input, resourceID: event.target.value })} /></label>
        <label className="is-wide"><span>恢复原因</span><input disabled={locked} value={input.reason} maxLength={512} placeholder="说明为什么需要执行该动作" onChange={(event) => setInput({ ...input, reason: event.target.value })} /></label>
        <label><span>事件引用（可选）</span><input disabled={locked} value={input.reference} maxLength={256} onChange={(event) => setInput({ ...input, reference: event.target.value })} /></label>
        <label><span>预期版本（可选）</span><input disabled={locked} type="number" min="0" step="1" value={input.expectedRevision} onChange={(event) => setInput({ ...input, expectedRevision: event.target.value })} /></label>
        {matchingAlerts.length === 0 ? <div className="recovery-gate is-wide" data-tone="warning"><AlertTriangle /><span><strong>没有可绑定的活跃告警</strong><small>{alertsState.kind === "failed" ? "告警证据读取失败，控制不会开放。" : "恢复动作只能从同一 Owner 的 firing / suppressed 告警发起。"}</small></span></div> : null}
        {failure ? <div className="recovery-gate is-wide" data-tone="critical"><ShieldAlert /><span><strong>控制未完成</strong><small>{failure instanceof MonitorAPIError ? failure.code : failure.message}</small></span></div> : null}
        <div className="recovery-form-actions is-wide">
          {receipt ? <button className="secondary-button" onClick={reset}>新建操作</button> : null}
          <button className="primary-button" disabled={!canSubmit} onClick={run}><RefreshCw className={submitting ? "is-spinning" : ""} />{receipt ? "重新验证同一操作" : "执行并验证"}</button>
        </div>
      </div>
      <div className="recovery-evidence">
        {receipt ? <>
          <div className="recovery-summary" data-tone={recoveryTone(receipt.verification.status)}><StatusPill tone={recoveryTone(receipt.verification.status)}>{recoveryStatusLabel(receipt.verification.status)}</StatusPill><strong>{receipt.control.operation_id}</strong><small>{receipt.control.replayed ? "幂等重放，只刷新验证证据" : "Owner mutation 已提交"} · {formatDateTime(receipt.verification.observed_at)}</small></div>
          <div className="evidence-step" data-tone={recoveryTone(receipt.verification.source.status)}><span>1</span><div><small>OWNER SOURCE</small><strong>{receipt.verification.source.resource_state}</strong><p>{receipt.verification.source.status === "verified" ? "Owner 权威状态已恢复" : receipt.verification.source.status === "failed" ? "Owner 判定恢复失败" : "Owner 仍在处理"}</p></div></div>
          <div className="evidence-step" data-tone={receipt.verification.source.queue_state === "converged" ? "normal" : receipt.verification.source.queue_state === "not_converging" ? "critical" : "warning"}><span>2</span><div><small>QUEUE CONVERGENCE</small><strong>{queueVerificationLabel(receipt.verification.source.queue_state)}</strong><p>{receipt.verification.source.queue_key || "此控制没有声明队列"}</p></div></div>
          <div className="evidence-step" data-tone={receipt.verification.alert.state === "resolved" ? "normal" : receipt.verification.alert.availability !== "available" ? "unknown" : "warning"}><span>3</span><div><small>ALERTMANAGER</small><strong>{alertVerificationLabel(receipt.verification.alert.state)}</strong><p>{receipt.verification.alert.name} · {availabilityLabel[receipt.verification.alert.availability]}</p></div></div>
        </> : <div className="recovery-empty"><CircleGauge /><strong>尚未执行恢复动作</strong><p>执行成功不等于恢复成功。这里会同时显示 Owner 状态、队列收敛和原告警是否消失。</p></div>}
      </div>
    </div>
  </section>
}

function ControlsPage({ state, reload, alertsState }: { state: ResourceState<ControlInventory>; reload: () => void; alertsState: ResourceState<AlertCenter> }) {
  const owner = currentQuery("owner")
  const [selected, setSelected] = useState<ControlEvidence>()
  return <StateSurface state={state} title="恢复控制能力" onRetry={reload}>{(value) => {
    const controls = value.controls.filter((control) => !owner || control.owner === owner)
    const alerts = alertsState.value?.alerts ?? []
    return <div className="control-page">
      <section className="control-callout"><Wrench /><div><strong>执行与恢复结论来自不同权威边界</strong><p>Runtime 负责 Identity 权限、Data Scope、幂等和 Audit；Owner 返回资源与队列状态；Monitor 只核验发起操作时绑定的告警是否消失。</p></div><div className="filter-stack"><ActiveFilter owner={owner} onClear={() => navigate("controls")} /><StatusPill tone={toneForStatus(value.availability)}>{availabilityLabel[value.availability]}</StatusPill></div></section>
      {value.execution_enabled && selected ? <RecoveryControlPanel key={`${selected.owner}:${selected.key}`} control={selected} alerts={alerts} alertsState={alertsState} onClose={() => setSelected(undefined)} /> : null}
      <section className="surface control-table"><SectionHeader kicker="SOURCE-OWNED CONTROLS" title={owner ? `${owner} · ${controls.length} 项恢复能力` : `${controls.length} 项恢复能力`} action={<span className={`readonly-badge ${value.execution_enabled ? "is-enabled" : ""}`}>{value.execution_enabled ? "CONTROL ENABLED" : "READ ONLY"}</span>} />
        <div className={`control-head ${value.execution_enabled ? "has-action" : ""}`}><span>Owner / Control</span><span>能力</span><span>风险</span><span>执行权限</span><span>最近证据</span>{value.execution_enabled ? <span>动作</span> : null}</div>
        {controls.map((control) => <div className={`control-row ${value.execution_enabled ? "has-action" : ""}`} key={`${control.owner}:${control.service || ""}:${control.key}`}><span className="owner-cell"><span className="owner-avatar">{control.owner.slice(0, 2).toUpperCase()}</span><span><strong>{controlActionKey(control)}</strong><small>{control.service || control.module || "Owner Provider"}</small></span></span><span className="control-label"><strong>{control.label}</strong><small>{control.effect === "write" ? "写操作" : control.effect}</small></span><span><StatusPill tone={controlRiskTone(control.risk)}>{control.risk === "high" ? "高风险" : control.risk === "medium" ? "中风险" : "低风险"}</StatusPill></span><code>{control.permission}</code><time>{formatDateTime(control.observed_at)}</time>{value.execution_enabled ? <button className="secondary-button control-action" onClick={() => setSelected(control)}>发起恢复</button> : null}</div>)}
        {controls.length === 0 ? <EmptyState title={owner ? `Owner ${owner} 暂无恢复控制证据` : "暂无恢复控制证据"} description={value.availability === "available" ? "当前 Owner 没有声明控制能力。" : "Prometheus 尚未返回 owner_control_info；这不是零能力结论，请检查采集链路。"} /> : null}
      </section>
    </div>
  }}</StateSurface>
}

function incidentIdentity(alert: AlertView): IncidentIdentity {
  return { fingerprint: alert.fingerprint, alert_name: alert.name, owner: alert.owner, service: alert.service, started_at: alert.started_at }
}

function operatorKey() {
  return `monitor-${crypto.randomUUID()}`
}

function AlertsPage({ state, reload }: { state: ResourceState<AlertCenter>; reload: () => void }) {
  const owner = currentQuery("owner")
  const [selected, setSelected] = useState<AlertView>()
  const [text, setText] = useState("")
  const [working, setWorking] = useState("")
  const [failure, setFailure] = useState("")
  const [maintenanceOwner, setMaintenanceOwner] = useState(owner)
  const [maintenanceService, setMaintenanceService] = useState("")
  const [maintenanceAlert, setMaintenanceAlert] = useState("")
  const [maintenanceReason, setMaintenanceReason] = useState("")
  const [maintenanceHours, setMaintenanceHours] = useState("2")
  async function perform(kind: "ack" | "note" | "maintenance") {
    if (!selected) return
    setWorking(kind)
    setFailure("")
    try {
      const identity = incidentIdentity(selected)
      if (kind === "ack") await acknowledgeIncident(identity, text.trim(), operatorKey())
      if (kind === "note") await addIncidentNote(identity, text.trim(), operatorKey())
      if (kind === "maintenance") {
        const startsAt = new Date()
        const endsAt = new Date(startsAt.getTime() + 2 * 60 * 60_000)
        await createMaintenanceWindow({ scope: { owner: selected.owner, service: selected.service, alert_name: selected.name }, starts_at: startsAt.toISOString(), ends_at: endsAt.toISOString(), reason: text.trim() || `Investigate ${selected.name}` }, operatorKey())
      }
      setText("")
      reload()
    } catch (error) {
      setFailure(error instanceof MonitorAPIError ? error.code : "monitoring.operator_state_unavailable")
    } finally {
      setWorking("")
    }
  }
  async function cancelWindow(id: string) {
    setWorking(id)
    setFailure("")
    try {
      await cancelMaintenanceWindow(id, operatorKey())
      reload()
    } catch (error) {
      setFailure(error instanceof MonitorAPIError ? error.code : "monitoring.operator_state_unavailable")
    } finally {
      setWorking("")
    }
  }
  async function createPlannedMaintenance() {
    const hours = Number(maintenanceHours)
    if (!maintenanceOwner.trim() || !maintenanceReason.trim() || !Number.isFinite(hours) || hours <= 0 || hours > 2160) return
    setWorking("planned")
    setFailure("")
    try {
      const startsAt = new Date()
      await createMaintenanceWindow({
        scope: { owner: maintenanceOwner.trim(), service: maintenanceService.trim() || undefined, alert_name: maintenanceAlert.trim() || undefined },
        starts_at: startsAt.toISOString(), ends_at: new Date(startsAt.getTime() + hours * 60 * 60_000).toISOString(), reason: maintenanceReason.trim(),
      }, operatorKey())
      setMaintenanceReason("")
      reload()
    } catch (error) {
      setFailure(error instanceof MonitorAPIError ? error.code : "monitoring.operator_state_unavailable")
    } finally {
      setWorking("")
    }
  }
  return <StateSurface state={state} title="告警" onRetry={reload}>{(value) => {
    const alerts = value.alerts.filter((alert) => !owner || alert.owner === owner)
    const selectedIncident = selected ? value.incidents.find((item) => item.identity.fingerprint === selected.fingerprint && item.identity.started_at === selected.started_at) : undefined
    const windows = value.maintenance_windows.filter((item) => !owner || item.scope.owner === owner)
    return <div className="incident-page">
      {value.management_enabled ? <section className="surface incident-workbench">
        <SectionHeader kicker="OPERATOR STATE" title={selected ? selected.summary || selected.name : "选择告警开始处置"} action={<span className="readonly-badge is-enabled">MANAGEMENT ENABLED</span>} />
        {selected ? <div className="incident-console">
          <div className="incident-context"><StatusPill tone={selected.severity === "critical" ? "critical" : "warning"}>{selected.state}</StatusPill><strong>{selected.owner} · {selected.service || "unknown service"}</strong><code>{selected.fingerprint}</code><small>触发于 {formatDateTime(selected.started_at)}</small></div>
          <div className="incident-editor"><label><span>确认说明 / 运维备注 / 维护原因</span><textarea value={text} onChange={(event) => setText(event.target.value)} maxLength={2048} placeholder="记录判断依据、负责人或处理计划" /></label><div className="incident-buttons"><button className="secondary-button" disabled={!!working || selectedIncident?.acknowledged} onClick={() => perform("ack")}>{selectedIncident?.acknowledged ? "已确认" : working === "ack" ? "确认中…" : "确认告警"}</button><button className="secondary-button" disabled={!!working || !text.trim()} onClick={() => perform("note")}>{working === "note" ? "记录中…" : "添加备注"}</button><button className="primary-button" disabled={!!working} onClick={() => perform("maintenance")}>{working === "maintenance" ? "创建中…" : "建立 2 小时维护窗"}</button></div>{failure ? <p className="operator-error">处置失败：{failure}</p> : null}</div>
          {selectedIncident ? <div className="incident-history"><strong>{selectedIncident.acknowledged ? `已由 ${selectedIncident.acknowledged_by} 确认` : "尚未确认"}</strong>{selectedIncident.acknowledgement_note ? <p>{selectedIncident.acknowledgement_note}</p> : null}{selectedIncident.notes.map((note) => <div key={note.id}><span>{note.created_by}</span><p>{note.body}</p><time>{formatDateTime(note.created_at)}</time></div>)}</div> : <div className="incident-history is-empty">尚无持久化处置记录</div>}
        </div> : <div className="incident-placeholder"><BellRing /><span><strong>处置证据与遥测证据分开保存</strong><small>Monitor SQLite 只保存确认、备注和维护窗；告警状态仍来自 Alertmanager。</small></span></div>}
      </section> : <section className="control-callout"><ShieldAlert /><div><strong>本地只读模式</strong><p>没有打开 Monitor SQLite，也不会创建 Alertmanager silence。生产 Identity 边界启用后才显示处置动作。</p></div></section>}
      <section className="surface alerts-page"><SectionHeader kicker="ALERTMANAGER" title={`${alerts.length} 条活跃或抑制告警`} action={<ActiveFilter owner={owner} onClear={() => navigate("alerts")} />}/>{alerts.length === 0 ? <EmptyState title={owner ? `Owner ${owner} 当前没有告警` : "当前没有告警"} description="这代表规则没有 firing；不代表缺测目标健康，请同时检查采集链路。" action={owner ? <button className="secondary-button" onClick={() => navigate("services", { owner })}>返回 Owner 详情</button> : undefined} /> : <div>{value.management_enabled ? <div className="alert-selection-hint">选择一条告警查看确认、备注与维护窗</div> : null}<div onClick={(event) => { const article = (event.target as HTMLElement).closest<HTMLElement>("[data-alert-key]"); if (article) setSelected(alerts.find((item) => `${item.fingerprint}:${item.started_at}` === article.dataset.alertKey)) }}><AlertList alerts={alerts} expanded selectable={value.management_enabled} /></div></div>}</section>
      {value.incidents.length > 0 ? <section className="surface incident-ledger"><SectionHeader kicker="INCIDENT LEDGER" title={`${value.incidents.length} 条最近处置记录`} />{value.incidents.map((incident) => <article key={incident.id}><StatusPill tone={incident.state === "resolved" ? "normal" : "warning"}>{incident.state}</StatusPill><div><strong>{incident.identity.alert_name}</strong><small>{incident.identity.owner} · {incident.identity.service || "unknown service"}</small></div><span>{incident.acknowledged ? `已确认 · ${incident.notes.length} 条备注` : `${incident.notes.length} 条备注`}</span><time>{formatDateTime(incident.updated_at)}</time></article>)}</section> : null}
      <section className="surface maintenance-list"><SectionHeader kicker="ALERTMANAGER SILENCES" title={`${windows.length} 个维护窗`} />{value.management_enabled ? <div className="maintenance-composer"><label><span>Owner *</span><input value={maintenanceOwner} onChange={(event) => setMaintenanceOwner(event.target.value)} placeholder="report" /></label><label><span>Service</span><input value={maintenanceService} onChange={(event) => setMaintenanceService(event.target.value)} placeholder="domainry-runtime" /></label><label><span>Alert name</span><input value={maintenanceAlert} onChange={(event) => setMaintenanceAlert(event.target.value)} placeholder="留空表示该 Owner 全部告警" /></label><label><span>时长（小时）</span><input type="number" min="0.1" max="2160" step="0.5" value={maintenanceHours} onChange={(event) => setMaintenanceHours(event.target.value)} /></label><label className="is-wide"><span>维护原因 *</span><input value={maintenanceReason} onChange={(event) => setMaintenanceReason(event.target.value)} maxLength={512} placeholder="变更、升级或容量操作" /></label><button className="primary-button" disabled={working === "planned" || !maintenanceOwner.trim() || !maintenanceReason.trim()} onClick={createPlannedMaintenance}>{working === "planned" ? "创建中…" : "创建维护窗"}</button></div> : null}{windows.length === 0 ? <EmptyState compact title="没有维护窗" description="维护窗会以精确 owner / service / alertname matcher 写入 Alertmanager。" /> : windows.map((window) => <article key={window.id}><div><StatusPill tone={window.status === "active" ? "normal" : window.status === "cancelled" || window.status === "expired" ? "unknown" : "warning"}>{window.status}</StatusPill><strong>{window.scope.owner}{window.scope.service ? ` · ${window.scope.service}` : ""}</strong><small>{window.scope.alert_name || "all alerts"}</small></div><p>{window.reason}</p><time>{formatDateTime(window.starts_at)} → {formatDateTime(window.ends_at)}</time>{value.management_enabled && window.status !== "cancelled" && window.status !== "expired" ? <button className="secondary-button" disabled={working === window.id} onClick={() => cancelWindow(window.id)}>{working === window.id ? "取消中…" : "取消维护窗"}</button> : null}</article>)}</section>
    </div>
  }}</StateSurface>
}

function AlertList({ alerts, expanded = false, selectable = false }: { alerts: AlertView[]; expanded?: boolean; selectable?: boolean }) {
  return <div className="alert-list">{alerts.map((alert) => <article className={`alert-row ${selectable ? "is-selectable" : ""}`} key={alert.fingerprint || `${alert.name}:${alert.started_at}`} data-alert-key={`${alert.fingerprint}:${alert.started_at}`} data-tone={alert.severity === "critical" ? "critical" : "warning"}>
    <span className="alert-icon"><AlertTriangle /></span><div className="alert-copy"><div><StatusPill tone={alert.severity === "critical" ? "critical" : "warning"}>{alert.state === "suppressed" ? "已抑制" : alert.severity || "告警"}</StatusPill><strong>{alert.summary || alert.name}</strong></div><p>{expanded ? alert.description : `${alert.owner || "unknown owner"}${alert.service ? ` · ${alert.service}` : ""}`}</p>{expanded ? <small>{alert.owner || "unknown owner"} · {alert.service || "unknown service"} · 触发于 {formatDateTime(alert.started_at)}</small> : null}</div><div className="alert-actions">{alert.runbook_url ? <a href={alert.runbook_url.startsWith("http") ? alert.runbook_url : `/${alert.runbook_url.replace(/^\/+/, "")}`} target="_blank" rel="noreferrer">Runbook <ArrowUpRight /></a> : null}{alert.dashboard_url ? <a href={alert.dashboard_url}>诊断 <ChevronRight /></a> : null}</div>
  </article>)}</div>
}

function initialTraceFilters(): TraceFilters {
  return { window: "1h", service: currentQuery("service"), owner: currentQuery("owner"), status: "", min_duration_ms: "", limit: 50 }
}

function TracesPage() {
  const [draft, setDraft] = useState<TraceFilters>(initialTraceFilters)
  const [filters, setFilters] = useState<TraceFilters>(initialTraceFilters)
  const [selected, setSelected] = useState<string[]>([])
  const [comparison, setComparison] = useState<TraceComparison>()
  const [timeline, setTimeline] = useState<ExecutionTimeline>()
  const [working, setWorking] = useState("")
  const [failure, setFailure] = useState("")
  const [note, setNote] = useState("")
  const loader = useCallback((signal: AbortSignal) => searchTraces(filters, signal), [filters])
  const { state, reload } = useResource(loader, [filters])
  const curationLoader = useCallback((signal: AbortSignal) => readTraceCuration(signal), [])
  const curation = useResource(curationLoader, [])
  const selectedTrace = state.value?.traces.find((trace) => trace.trace_id === selected[0])
  function toggle(traceID: string) {
    setComparison(undefined)
    setSelected((current) => current.includes(traceID) ? current.filter((item) => item !== traceID) : [...current.slice(-1), traceID])
  }
  async function runComparison() {
    if (selected.length !== 2) return
    setWorking("compare"); setFailure("")
    try { setComparison(await compareTraces(selected[0], selected[1])) }
    catch (error) { setFailure(error instanceof MonitorAPIError ? error.code : "monitoring.trace_compare_unavailable") }
    finally { setWorking("") }
  }
  async function openTimeline(trace: TraceSummary) {
    setWorking(`timeline:${trace.trace_id}`); setFailure("")
    try { setTimeline(await readExecutionTimeline(filters, trace)) }
    catch (error) { setFailure(error instanceof MonitorAPIError ? error.code : "monitoring.execution_unavailable") }
    finally { setWorking("") }
  }
  async function curate(kind: "positive" | "negative" | "case") {
    if (!selectedTrace) return
    setWorking(kind); setFailure("")
    try {
      if (kind === "case") await createEvaluationCase(selectedTrace.trace_id, note.trim() || "Failed execution requires regression coverage", operatorKey())
      else await addTraceFeedback(selectedTrace.trace_id, kind, note.trim(), operatorKey())
      setNote(""); curation.reload()
    } catch (error) { setFailure(error instanceof MonitorAPIError ? error.code : "monitoring.operator_state_unavailable") }
    finally { setWorking("") }
  }
  return <div className="trace-page">
    <section className="trace-callout"><GitBranch /><div><strong>LangSmith 式执行列表，Grafana Tempo 查看完整链路</strong><p>这里默认只列业务 HTTP 与 Owner execution，排除 metrics、健康检查和无 Owner 的轮询噪声；Span 树、瀑布、属性、service graph、exemplar 和 trace-to-logs 继续复用 Grafana。</p></div><a className="secondary-button" href="http://127.0.0.1:3300/explore" target="_blank" rel="noreferrer">打开 Grafana Explore <ExternalLink /></a></section>
    <form className="trace-filter surface" onSubmit={(event) => { event.preventDefault(); setFilters({ ...draft }) }}>
      <label><span>时间范围</span><select value={draft.window} onChange={(event) => setDraft({ ...draft, window: event.target.value as TraceFilters["window"] })}><option value="15m">最近 15 分钟</option><option value="1h">最近 1 小时</option><option value="6h">最近 6 小时</option><option value="24h">最近 24 小时</option></select></label>
      <label><span>服务</span><input value={draft.service} onChange={(event) => setDraft({ ...draft, service: event.target.value })} placeholder="domainry-runtime" /></label>
      <label><span>Owner</span><input value={draft.owner} onChange={(event) => setDraft({ ...draft, owner: event.target.value })} placeholder="runtime / agent" /></label>
      <label><span>状态</span><select value={draft.status} onChange={(event) => setDraft({ ...draft, status: event.target.value as TraceFilters["status"] })}><option value="">全部状态</option><option value="error">失败</option><option value="ok">成功</option><option value="unknown">未知</option></select></label>
      <label><span>最小耗时</span><input inputMode="numeric" value={draft.min_duration_ms} onChange={(event) => setDraft({ ...draft, min_duration_ms: event.target.value })} placeholder="例如 500 ms" /></label>
      <button className="primary-button" type="submit"><Search />查询证据</button>
    </form>
    {failure ? <div className="inline-warning" role="alert"><AlertTriangle /><span><strong>Trace 操作失败</strong><small>{failure}</small></span></div> : null}
    <StateSurface state={state} title="Trace 摘要" onRetry={reload}>{(value) => <TraceResults value={value} onReload={reload} selected={selected} onToggle={toggle} onTimeline={openTimeline} working={working} onCompare={runComparison} />}</StateSurface>
    {comparison ? <TraceComparisonPanel value={comparison} /> : null}
    {timeline ? <ExecutionTimelinePanel value={timeline} /> : null}
    <StateSurface state={curation.state} title="Trace 反馈" onRetry={curation.reload}>{(value) => <TraceCurationPanel value={value} selected={selectedTrace} note={note} onNote={setNote} onCurate={curate} working={working} />}</StateSurface>
  </div>
}

function TraceResults({ value, onReload, selected, onToggle, onTimeline, working, onCompare }: { value: TraceSearchResult; onReload: () => void; selected: string[]; onToggle: (id: string) => void; onTimeline: (trace: TraceSummary) => void; working: string; onCompare: () => void }) {
  return <section className="surface trace-results"><SectionHeader kicker="TEMPO" title={`${value.traces.length} 条业务执行`} action={<div className="trace-result-actions"><span className="query-cost">扫描 {value.inspected_traces_known ? formatNumber(value.inspected_traces) : "未知"} traces · {formatBytes(value.inspected_bytes)}</span><button className="secondary-button" disabled={selected.length !== 2 || working === "compare"} onClick={onCompare}><Columns3 />{working === "compare" ? "对比中…" : `对比 ${selected.length}/2`}</button></div>} />{value.traces.length === 0 ? <EmptyState title="当前范围没有匹配的业务执行" description="扩大时间范围或减少筛选；Trace 搜索有界且不会把空结果解释为系统健康。" action={<button className="secondary-button" onClick={onReload}>重新查询</button>} /> : <TraceRows traces={value.traces} expanded selected={selected} onToggle={onToggle} onTimeline={onTimeline} working={working} />}</section>
}

function TraceRows({ traces, expanded = false, selected = [], onToggle, onTimeline, working = "" }: { traces: TraceSummary[]; expanded?: boolean; selected?: string[]; onToggle?: (id: string) => void; onTimeline?: (trace: TraceSummary) => void; working?: string }) {
  return <div className={`trace-rows ${expanded ? "is-expanded" : ""}`}>{traces.map((trace) => <TraceRow key={trace.trace_id} trace={trace} selected={selected.includes(trace.trace_id)} onToggle={onToggle} onTimeline={onTimeline} working={working} />)}</div>
}

function TraceRow({ trace, selected = false, onToggle, onTimeline, working = "" }: { trace: TraceSummary; selected?: boolean; onToggle?: (id: string) => void; onTimeline?: (trace: TraceSummary) => void; working?: string }) {
  const [opening, setOpening] = useState(false)
  async function openTrace() {
    setOpening(true)
    try {
      const link = trace.grafana_url ? { grafana_url: trace.grafana_url } : await readTraceLink(trace.trace_id)
      window.open(link.grafana_url, "_blank", "noopener,noreferrer")
    } finally {
      setOpening(false)
    }
  }
  const canAggregate = !!trace.thread_id || (!!trace.owner && !!trace.owner_execution_id)
  return <div className={`trace-row ${selected ? "is-selected" : ""}`}>
    <span className="trace-select">{onToggle ? <input type="checkbox" checked={selected} onChange={() => onToggle(trace.trace_id)} aria-label={`选择 Trace ${trace.trace_id}`} /> : null}<StatusPill tone={toneForStatus(trace.status)}>{traceStatusLabel[trace.status]}</StatusPill></span><span className="trace-operation"><strong>{trace.root_name || "unnamed operation"}</strong><small>{trace.root_service || "unknown service"}{trace.owner ? ` · ${trace.owner}` : ""}{trace.owner_execution_id ? ` · ${trace.owner_execution_id}` : ""}{trace.thread_id ? ` · thread ${trace.thread_id.slice(0, 16)}` : ""}</small></span><code>{trace.trace_id.slice(0, 12)}</code><span className="mono-data">{formatDuration(trace.duration_known ? trace.duration_ms : undefined)}</span><time>{formatDateTime(trace.started_at)}</time><span className="trace-actions">{canAggregate && onTimeline ? <button className="trace-text-action" onClick={() => onTimeline(trace)} disabled={working === `timeline:${trace.trace_id}`}>{trace.thread_id ? "Thread" : "Execution"}</button> : null}{trace.owner ? <MonitorLink route="services" filters={{ owner: trace.owner }}>Owner</MonitorLink> : null}<button className="trace-open" onClick={() => void openTrace()} disabled={opening} aria-label="在 Grafana 打开 Trace"><ExternalLink /></button></span>
  </div>
}

function metricValue(value: number | undefined, kind: "duration" | "cost" | "number" = "number") {
  if (value === undefined) return "未知"
  if (kind === "duration") return formatDuration(value)
  if (kind === "cost") return `$${value.toFixed(6)}`
  return formatNumber(value)
}

function TraceComparisonPanel({ value }: { value: TraceComparison }) {
  const rows: Array<[string, number | undefined, number | undefined, "duration" | "cost" | "number"]> = [
    ["耗时", value.left.duration_ms, value.right.duration_ms, "duration"], ["Span", value.left.span_count, value.right.span_count, "number"],
    ["模型调用", value.left.model_call_count, value.right.model_call_count, "number"], ["工具调用", value.left.tool_call_count, value.right.tool_call_count, "number"],
    ["Token", value.left.total_tokens, value.right.total_tokens, "number"], ["Cost", value.left.cost_usd, value.right.cost_usd, "cost"],
    ["首 Token", value.left.first_token_ms_avg, value.right.first_token_ms_avg, "duration"],
  ]
  return <section className="surface trace-comparison"><SectionHeader kicker="COMPARE" title="两次执行差异" action={<span className="query-cost">右侧减左侧 · 缺失数据不补 0</span>} /><div className="comparison-head"><code>{value.left.trace_id.slice(0, 12)}</code><span>指标</span><code>{value.right.trace_id.slice(0, 12)}</code></div>{rows.map(([label, left, right, kind]) => <div className="comparison-row" key={label}><strong>{metricValue(left, kind)}</strong><span>{label}</span><strong>{metricValue(right, kind)}</strong></div>)}<div className="sequence-compare"><div><span>左 · Tool sequence</span><p>{value.left.tool_sequence.join(" → ") || "未知"}</p></div><div><span>右 · Tool sequence</span><p>{value.right.tool_sequence.join(" → ") || "未知"}</p></div></div></section>
}

function ExecutionTimelinePanel({ value }: { value: ExecutionTimeline }) {
  return <section className="surface execution-timeline"><SectionHeader kicker={value.aggregation_kind === "thread" ? "THREAD" : "OWNER EXECUTION"} title={`${value.trace_count} 次运行 · ${value.error_count} 次失败`} action={<code>{value.aggregation_key}</code>} /><div className="timeline-metrics"><div><span>总耗时</span><strong>{metricValue(value.total_duration_ms, "duration")}</strong></div><div><span>Token</span><strong>{metricValue(value.total_tokens)}</strong></div><div><span>Cost</span><strong>{metricValue(value.cost_usd, "cost")}</strong></div></div><TraceRows traces={value.traces} expanded /></section>
}

function TraceCurationPanel({ value, selected, note, onNote, onCurate, working }: { value: TraceCurationSnapshot; selected?: TraceSummary; note: string; onNote: (value: string) => void; onCurate: (kind: "positive" | "negative" | "case") => void; working: string }) {
  return <section className="surface trace-curation"><SectionHeader kicker="ONLINE QUALITY" title="反馈、Evaluation case 与质量趋势" action={<span className={`readonly-badge ${value.management_enabled ? "is-enabled" : ""}`}>{value.management_enabled ? "MANAGEMENT ENABLED" : "READ ONLY"}</span>} />
    {value.quality_trend.length ? <div className="quality-trend">{value.quality_trend.map((point) => <div key={point.date}><span>{point.date.slice(5)}</span><div><i style={{ width: `${point.score * 100}%` }} /></div><strong>{(point.score * 100).toFixed(0)}%</strong><small>{point.total} feedback</small></div>)}</div> : <div className="quality-empty">还没有反馈样本；缺失日期不会补成 0。</div>}
    {value.management_enabled ? <div className="curation-composer"><div><strong>{selected ? `已选择 ${selected.trace_id.slice(0, 12)}` : "先在上方选择一个 Trace"}</strong><small>{selected ? `${selected.owner || "unknown owner"} · ${traceStatusLabel[selected.status]}` : "一次最多选择两个；反馈作用于第一个"}</small></div><input value={note} onChange={(event) => onNote(event.target.value)} maxLength={2048} placeholder="反馈说明或 Evaluation case 原因" /><button disabled={!selected || !!working} onClick={() => onCurate("positive")}><ThumbsUp />正向</button><button disabled={!selected || !!working} onClick={() => onCurate("negative")}><ThumbsDown />负向</button><button disabled={!selected || selected.status !== "error" || !!working} onClick={() => onCurate("case")}><FlaskConical />转为 Case</button></div> : <div className="quality-empty">本地只读模式不会写入反馈或 Evaluation case。</div>}
    <div className="curation-ledger"><div><strong>{value.feedback.length}</strong><span>反馈</span></div><div><strong>{value.evaluation_cases.length}</strong><span>Evaluation cases</span></div><div><strong>{value.feedback.filter((item) => item.rating === "negative").length}</strong><span>负向样本</span></div></div>
  </section>
}

function PipelinePage({ state, reload }: { state: ResourceState<PipelineSnapshot>; reload: () => void }) {
  return <StateSurface state={state} title="采集链路" onRetry={reload}>{(value) => <section className="surface pipeline-page"><SectionHeader kicker="OBSERVABILITY OF OBSERVABILITY" title="监控链路状态" /><div className="pipeline-flow"><PipelineStage icon={<ServerCog />} label="Domainry targets" /><ChevronRight /><PipelineStage icon={<Activity />} label="Collector / Alloy" /><ChevronRight /><PipelineStage icon={<DatabaseZap />} label="Prometheus · Tempo · Loki" /><ChevronRight /><PipelineStage icon={<BellRing />} label="Monitor · Alertmanager" /></div><PipelineList signals={value.signals} expanded /></section>}</StateSurface>
}

function PipelineStage({ icon, label }: { icon: ReactNode; label: string }) {
  return <div className="pipeline-stage"><span>{icon}</span><strong>{label}</strong></div>
}

function PipelineList({ signals, expanded = false }: { signals: PipelineSignal[]; expanded?: boolean }) {
  if (signals.length === 0) return <EmptyState compact title="监控链路证据未知" description="后端尚未返回 signal backend 状态。" />
  return <div className={`pipeline-list ${expanded ? "is-expanded" : ""}`}>{signals.map((signal) => <div className="pipeline-row" key={signal.key}><span className="pipeline-symbol" data-tone={toneForStatus(signal.availability)}>{signal.availability === "available" ? <CheckCircle2 /> : <AlertTriangle />}</span><div><strong>{signal.label}</strong><small>{signal.detail}</small></div><StatusPill tone={toneForStatus(signal.availability)}>{availabilityLabel[signal.availability]}</StatusPill><time>{formatDateTime(signal.observed_at)}</time></div>)}</div>
}

function EmptyState({ title, description, action, compact = false }: { title: string; description: string; action?: ReactNode; compact?: boolean }) {
  return <div className={`empty-state ${compact ? "is-compact" : ""}`}><CircleGauge /><div><strong>{title}</strong><p>{description}</p></div>{action}</div>
}

function capacityStatusLabel(diagnosis: Diagnosis) {
  if (diagnosis.code === "capacity.limit_unknown") return "上限未知"
  if (diagnosis.evidence.availability !== "available") return availabilityLabel[diagnosis.evidence.availability]
  return severityLabel[diagnosis.severity]
}

export default function App() {
  const [locationKey, setLocationKey] = useState(() => window.location.pathname + window.location.search)
  const route = routeFromPath(window.location.pathname)
  useEffect(() => {
    const update = () => setLocationKey(window.location.pathname + window.location.search)
    window.addEventListener("popstate", update)
    return () => window.removeEventListener("popstate", update)
  }, [])
  const overviewLoader = useCallback((signal: AbortSignal) => readOverview(signal), [])
  const capacityLoader = useCallback((signal: AbortSignal) => readCapacity(signal), [])
  const capacityReportLoader = useCallback((signal: AbortSignal) => readCapacityReport(signal), [])
  const alertsLoader = useCallback((signal: AbortSignal) => readAlerts(signal), [])
  const servicesLoader = useCallback((signal: AbortSignal) => readServices(signal), [])
  const controlsLoader = useCallback((signal: AbortSignal) => readControls(signal), [])
  const queuesLoader = useCallback((signal: AbortSignal) => readQueues(signal), [])
  const pipelineLoader = useCallback((signal: AbortSignal) => readPipeline(signal), [])
  const overview = useResource(overviewLoader, [])
  const capacity = useResource(capacityLoader, [])
  const capacityReport = useResource(capacityReportLoader, [])
  const alerts = useResource(alertsLoader, [])
  const services = useResource(servicesLoader, [])
  const controls = useResource(controlsLoader, [])
  const queues = useResource(queuesLoader, [])
  const pipeline = useResource(pipelineLoader, [])
  const active = useMemo(() => {
    if (route === "capacity") return capacity
    if (route === "queues") return queues
    if (route === "alerts") return alerts
    if (route === "services") return services
    if (route === "controls") return controls
    if (route === "pipeline") return pipeline
    return overview
  }, [alerts, capacity, controls, overview, pipeline, queues, route, services])
  const controlEnabled = route === "controls" && controls.state.value?.execution_enabled === true
  const refreshing = active.state.kind === "loading" || (route === "capacity" && capacityReport.state.kind === "loading")
  const reloadActive = route === "capacity" ? () => { capacity.reload(); capacityReport.reload() } : active.reload
  return <AppShell route={route} refreshing={refreshing} onRefresh={reloadActive} controlEnabled={controlEnabled}>
    {route === "overview" ? <OverviewPage {...overview} /> : null}
    {route === "capacity" ? <CapacityPage {...capacity} reportState={capacityReport.state} reloadReport={capacityReport.reload} /> : null}
    {route === "queues" ? <QueuesPage {...queues} /> : null}
    {route === "services" ? <ServicesPage {...services} /> : null}
    {route === "controls" ? <ControlsPage {...controls} alertsState={alerts.state} /> : null}
    {route === "alerts" ? <AlertsPage {...alerts} /> : null}
    {route === "traces" ? <TracesPage key={locationKey} /> : null}
    {route === "pipeline" ? <PipelinePage {...pipeline} /> : null}
  </AppShell>
}
