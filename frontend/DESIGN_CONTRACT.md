# Domainry Monitor UI Design Contract

## Product intent

Domainry Monitor is the single operational surface for every Domainry owner. Its first screen must answer four questions without requiring PromQL, TraceQL, or a Grafana dashboard:

1. Is the system healthy?
2. Which capacity boundary is closest, and what are current, limit, headroom, and exhaustion/drain ETA?
3. Which owner or dependency is the root cause?
4. Which trace, span, log, alert, and runbook prove that conclusion?

Grafana remains an expert escape hatch. It is not the primary product UI.

## Evidence and references

- Domainry Admin establishes the product language: cool near-white canvas, 232px rail, 58px masthead, 8-12px radii, thin neutral borders, restrained blue accent, dense operational tables, Inter/PingFang/system typography, and monospaced tabular evidence.
- Verdent Enterprise Knowledge Operations establishes the diagnostic hierarchy: conclusion first, then current/limit/headroom, trend, ETA, evidence, immediate action, and long-term action. Unknown or stale evidence is never painted green or converted to zero.
- LangSmith establishes the trace investigation path: move from a failed execution to its timing, error, attributes, and surrounding context without losing orientation. Grafana Tempo already provides the generic tree, waterfall, and span inspector, so Monitor links into it instead of rebuilding it.

These references influence information architecture. Domainry's existing visual identity remains authoritative.

## Visual system

- Canvas: `hsl(220 20% 98%)`; surfaces are white or one neutral step above the canvas.
- Text: cool navy `hsl(228 24% 17%)`; muted text `hsl(220 9% 46%)`.
- Primary: Domainry blue `hsl(208 74% 49%)`; it marks selection and navigation, not generic decoration.
- Health tones: green only for fresh and explicitly available evidence; amber for warning; red for critical/error; gray with a dashed cue for unknown, stale, or not configured.
- Typography: Inter, PingFang SC, Microsoft YaHei, system sans. Trace IDs, values, timestamps, and span durations use SFMono/Menlo/monospace with tabular numerals.
- Radius: 8px controls, 10-12px surfaces. Shadows are limited to floating inspectors and sticky overlays.
- Density: 36-40px operational rows, 44px minimum touch target at narrow viewports.

## Shell and navigation

- Fixed 232px desktop rail with Monitor mark, environment identity, Overview, Capacity, Services, Alerts, Traces, and Pipeline.
- Sticky 58px masthead contains page context, evidence freshness, refresh, and the Grafana expert link.
- The main content width is fluid. Trace exploration intentionally uses the full viewport.
- At <= 980px the rail becomes a compact top navigation. At <= 720px multi-column inspector panels stack and all controls retain a 44px touch target.

## Core surfaces

### Overview

- Conclusion banner: severity + plain-language conclusion + root cause + impact.
- Capacity boundary strip: current, limit, headroom, utilization, ETA, freshness, and owner for the nearest boundaries.
- Active alerts and recent failed traces link directly to evidence.
- Pipeline status distinguishes target collection, metrics, traces, logs, and alert delivery.

### Capacity

- Every card displays the resource boundary name, owner, availability, current / limit, headroom, utilization, trend, and drain/exhaustion ETA.
- Unknown, stale, and not configured are explicit states with reasons. Missing data never becomes zero.
- Immediate action and runbook remain adjacent to evidence.

### Traces

- Monitor shows bounded recent-failure and slow-trace evidence: root operation, service, started time, duration, status, and trace ID.
- Each row opens a server-generated Grafana Tempo deep link in a new tab with the trace ID and bounded time range.
- Owner rows link to the same owner's capacity, alert, and bounded Trace evidence; Trace rows link back to the Owner detail filter without carrying raw content in the URL.
- Grafana owns search, span tree, waterfall, span inspector, service graph, exemplar, and trace-to-logs. Monitor does not duplicate or iframe those surfaces.
- The Monitor UI never constructs arbitrary TraceQL, PromQL, LogQL, datasource UIDs, or Grafana URL state.
- Sensitive prompt, SQL, input/output, credential, and token payloads never enter the OTel allowlist and therefore cannot appear in Grafana.
- Span events are dropped at Collector egress, status messages and trace state are cleared, arbitrary span names are replaced by stable allowlisted operation metadata, and all retained attribute values are bounded.

## Interaction and state rules

- Loading uses stable skeleton geometry; existing evidence remains visible during background refresh.
- Empty means the query completed with no rows and recommends a bounded filter change.
- Unavailable means a backend or signal is unknown; it shows a stable error code and retry.
- Stale shows the last observation time and removes all healthy claims.
- Keyboard: trace rows and span rows are focusable; Enter opens/selects; Escape closes the narrow-screen inspector.
- Motion is limited to 120-180ms opacity/transform transitions and disabled for `prefers-reduced-motion`.

## Content rules

- Start with the conclusion, then state the root cause and impact in plain Chinese.
- Numbers always include a unit or a ratio. Capacity pairs use `current / limit`.
- Prefer stable owner, service, module, and execution identities over implementation class names.
- Show only server-approved attributes. Never print raw backend errors or query text.

## Acceptance viewports and states

- Desktop: 1440x900 and 1728x1117.
- Tablet: 1024x768.
- Mobile diagnostic fallback: 390x844.
- Required visual states: healthy, warning, critical, unknown, stale, empty trace query, backend unavailable, long trace/span names, deep span nesting, and 200-row bounded result set.
