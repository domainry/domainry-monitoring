# Domainry Monitor

Domainry Monitor is the Enterprise observability control plane. It answers which owner is failing, how much capacity is in use versus its limit, what remains, and where operators should drill into trace and log evidence.

## Product boundary

- Domainry Monitor owns the UI, normalized diagnosis, product APIs, alerts, runbooks, and the local Prometheus/Alertmanager/Tempo/Loki/Collector/Grafana stack.
- Grafana Tempo owns trace search, span tree, waterfall, span inspection, service graph, exemplars, and trace-to-logs. Monitor creates bounded server-side deep links; it does not implement a second trace explorer or embed Grafana in an iframe.
- Prometheus pulls metrics. OTLP pushes traces through the Collector. Alloy collects JSON process logs. Typed owner snapshots supplement those signals with source-owned capacity, queue, dependency, SLO, and control facts.
- Monitoring backend failures must not block business requests or workers. Missing, stale, and unconfigured signals stay explicit and are never converted to zero or green.

## Typed target contract

The repository consumes `domainry-monitoring-sdk v0.2.0`. There is no v1 `Health`, `Metrics`, or `map[string]any` compatibility path.

Embedded Runtime composition supplies a `modulehost.Host` with a stable target identity and a provider registry:

```go
binding, err := monitoringmodule.NewFactory(monitoringmodule.Options{}).OpenModule(
    ctx,
    monitoringsdk.ApplicationRef{RuntimeID: "runtime"},
    host,
)
```

The module binding exposes `Snapshot(ctx)` and an ops-only `GET /monitoring/v2/snapshot` adapter protected by the exact internal permission `monitoring.snapshot.read`.

Standalone Domainry services expose the same v2 descriptor/snapshot contract at their internal target boundary. Monitor-side collection uses the SDK remote client with a bounded response, timeout, authenticated pull, strict JSON decoder, and Foundation-instrumented transport.

## Monitor product API

Health endpoints:

- `GET /live`
- `GET /ready`

Identity-protected product endpoints:

- `GET /api/monitoring/v2/overview`
- `POST /api/monitoring/v2/diagnosis-summary`
- `GET /api/monitoring/v2/services`
- `GET /api/monitoring/v2/modules`
- `GET /api/monitoring/v2/controls`
- `GET /api/monitoring/v2/capacities`
- `GET /api/monitoring/v2/queues`
- `GET /api/monitoring/v2/diagnoses`
- `GET /api/monitoring/v2/capacity-report`
- `GET /api/monitoring/v2/alerts`
- `GET /api/monitoring/v2/traces`
- `GET /api/monitoring/v2/traces/compare`
- `GET /api/monitoring/v2/executions`
- `GET /api/monitoring/v2/traces/{traceID}/link`
- `GET /api/monitoring/v2/trace-curation`
- `GET /api/monitoring/v2/logs`
- `GET /api/monitoring/v2/pipeline`
- `POST /api/monitoring/v2/controls/{owner}/{control}`
- `POST /api/monitoring/v2/incidents/acknowledgements`
- `POST /api/monitoring/v2/incidents/notes`
- `POST /api/monitoring/v2/maintenance-windows`
- `DELETE /api/monitoring/v2/maintenance-windows/{id}`
- `POST /api/monitoring/v2/trace-feedback`
- `POST /api/monitoring/v2/evaluation-cases`

Production startup opens Domainry Identity from `IDENTITY_*` configuration,
reconciles the declared `monitoring.*` permissions, publishes
`monitoring_viewer` and `monitoring_operator` role templates, and applies
authentication, password-change, and exact-permission guards per route. The
internal target/service credential is not accepted as a product-user
credential.

Recovery execution is disabled unless `MONITOR_CONTROL_ORIGIN` and
`MONITOR_CONTROL_VERIFICATION_KEY_FILE` are configured together. The origin is
the authenticated Runtime monitoring/ops origin; the key file must contain a private
32..4096 byte HMAC key mounted as a secret. Monitor forwards only the
Identity-verified caller credential, tenant and idempotency key to Runtime.
It never trusts a browser-supplied tenant header. Runtime/Owner keep
authority over mutation, data scope, Audit, resource state and queue state;
Monitor binds the first request to an exact active Alertmanager fingerprint and
uses a signed 24-hour proof to verify that the same alert later disappears.
Missing Alertmanager evidence remains `pending/unknown` and is never reported
as resolved.

Authenticated startup also requires one absolute `MONITOR_DATABASE_PATH`.
Monitor uses that single SQLite file only for tenant-scoped incident
acknowledgements, append-only operator notes, maintenance windows, and their
idempotency receipts. Monitor owns the schema and applies it through one
`_schema_migrations` ledger before serving authenticated operator routes. It
does not copy Prometheus samples, Tempo spans, Loki
entries, Alertmanager alert state, or Owner business state. Alert management
mutations require the exact `monitoring.alert.manage` permission and a caller
`Idempotency-Key`; maintenance windows create exact non-regex Alertmanager
silences for `owner` plus optional `service_name` and `alertname` matchers.

`MONITOR_LOCAL_READ_ONLY=true` is reserved for the loopback-only local Compose
deployment. It does not open SQLite or expose alert-management mutations and
must not be used on a remotely reachable listener.

AI diagnosis is optional and never replaces the deterministic diagnosis. To
enable it, configure `MONITOR_AI_DIAGNOSIS_ENDPOINT`,
`MONITOR_AI_DIAGNOSIS_MODEL`, and the absolute secret-file path
`MONITOR_AI_DIAGNOSIS_API_KEY_FILE` together in authenticated mode. The
endpoint must implement the OpenAI-compatible chat-completions JSON envelope;
plain HTTP is accepted only for a literal loopback address. Monitor constructs
the prompt exclusively from the typed `monitoring.diagnosis.evidence.v1`
contract. Alert annotations, logs, trace IDs, business payloads, and
browser-supplied text never enter the model request. Results are explicitly
classified as inference, bounded and strictly decoded, cached for five minutes,
and discarded without exposing upstream errors when the provider fails.

## Local stack

The single-instance stack is under `deploy/private-local/observability`. It binds Monitor, Prometheus, Alertmanager, Grafana, and Alloy to loopback; Tempo, Loki, and the Collector remain on the internal Docker network.

Private Domainry Go modules are downloaded as released package tags. The Docker build uses a BuildKit SSH mount; no key or dependency source is copied into the final image.

See [`deploy/private-local/observability/README.md`](deploy/private-local/observability/README.md) for build and startup commands.

Monitor centrally owns the module alert policy and runbooks. In particular,
`report-rules.yml` and `docs/runbooks/report-snapshots.md` alert on Report-owned
snapshot recovery/concurrency and the Report-to-Data-Exchange submission
boundary. Durable export queue, artifact capacity, execution concurrency, and
final completion remain under the Data Exchange owner and are not duplicated
as Report metrics.

`audit-rules.yml` and `docs/runbooks/audit-events.md` cover Audit-owned logical
event storage and append failures. Archive, retention cleanup, purge, and legal
holds remain Lifecycle-owned and are intentionally not duplicated as Audit
queues.

`lifecycle-rules.yml` and `docs/runbooks/lifecycle-cleanup.md` cover the one
real cleanup worker slot, durable recovery backlog, five-minute terminal SLO,
and active legal-hold context. Legal holds are displayed as governance facts;
their existence alone does not page an operator.

`metadata-rules.yml` and `docs/runbooks/metadata-projection.md` cover catalog
lag backed by a newer immutable version, exact current/version integrity drift,
and failures at real source-snapshot or localized-text projection boundaries.
Static definition age is not treated as lag.

`plane-rules.yml` and `docs/runbooks/plane-delivery.md` cover the two enforced
Plane admission pools, immutable Application Delivery integrity, build versus
manifest dependency-train drift, Verdent Passport availability, and bootstrap
success. The release CLI is not represented as a server queue because Plane
has no such worker or durable job state.

`library-rules.yml`, the `Domainry Embedded Libraries` Grafana dashboard, and
`docs/runbooks/embedded-libraries.md` cover process-owned Foundation,
Connectors, and Tools execution telemetry. ORM execution stays on the same
host-owned SQL metrics and trace boundary. These libraries never become
standalone services or Prometheus targets.

`delivery-rules.yml` and `docs/runbooks/delivery-lifecycle.md` cover exact
per-scope attachment limits, the manual confirmed-Feature backlog, unknown
deployment reconciliation, immutable Release identity, and the deployment
completion SLO. Delivery has no background Feature worker, so a static backlog
is visible without being mislabeled as a failed execution pool.

`im-rules.yml` and `docs/runbooks/im-delivery.md` cover exact database-pool
capacity plus the synchronous message commit dependency and SLO. Current SSE
connections remain visible without a fabricated ceiling. IM has no server-side
send queue or external delivery Provider, while login/session and attachment
storage remain owned by Identity and Knowledge respectively.

`evaluation-rules.yml` and `docs/runbooks/evaluation-runs.md` cover the one
sequential attempt slot, frozen suite-wide model/cost budgets, in-memory run
plan, attempt outcomes, and the Tempo run/attempt/model-call tree. Evaluation
is currently an exclusive-output CLI, so Monitor does not register a fake
always-on target before a real Runtime or service host owns its lifecycle.

## Source layout

- `module`: thin embedded topology facade.
- `saas`: thin standalone Monitor product facade.
- `cmd/monitoring-server`: the only standalone Monitor process entrypoint.
- `internal/application/monitoring`: query, capacity normalization, deterministic diagnosis, and evidence models.
- `internal/assembly`: topology composition and Identity boundary.
- `internal/infrastructure/observability`: fixed Prometheus, Alertmanager, Tempo, Loki, and Grafana adapters.
- `internal/transport/http`: target and product HTTP delivery.
- `frontend`: Domainry-owned operations UI; Grafana is the expert trace view.
