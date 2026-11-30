# Domainry Monitor local observability

This directory owns one local Domainry Monitor stack. It is deliberately
separate from the business Compose lifecycle and joins the existing business
network only to scrape and collect telemetry.

## Topology

- Domainry Monitor Server: `http://127.0.0.1:8090`
- Domainry Monitor ops listener: internal-only `domainry-monitoring-server:8093`
- Grafana expert console: `http://127.0.0.1:3300`
- Prometheus: `http://127.0.0.1:9091`
- Alertmanager: `http://127.0.0.1:9094`
- Alloy diagnostics: `http://127.0.0.1:12346`
- OTel Collector HTTP receiver: `http://127.0.0.1:4318` (host Runtime/SaaS trace ingress only)
- Tempo and Loki publish no host port.

The Domainry Monitor Server remains the product surface for overview, capacity,
alerts, and diagnosis. Grafana Tempo is the Trace tree, waterfall, span
inspector, service graph, exemplar, and trace-to-logs surface.

## Start

Start exactly one business stack and one local Plane instance first. Prometheus
discovers every JSON file under `prometheus/targets/` every 30 seconds. The
checked-in `standalone.json` catalog covers Identity, Agent, Integration,
Knowledge, Scheduler, Notification, and Delivery using their stable private
service names and ops-capable listener ports. Those entries are marked
`target_required=optional` for the local stack: a service that is not started
still appears as unavailable in Monitor, but does not page. Production
deployment generation must keep the same `service_name`/`owner` contract and
set `target_required=required` for services that are part of that installation.

The local Runtime process must bind its fixed ops listener to
`0.0.0.0:8083`; Prometheus scrapes it through `host.docker.internal:8083`.
The fixed local Plane listener is scraped through `host.docker.internal:8283`,
and the one fixed standalone IM listener through `host.docker.internal:8092`.
Host processes export OTLP/HTTP traces to `http://127.0.0.1:4318/v1/traces`.
Edit `prometheus/targets/domainry.json` only when the deployment uses different
stable listener ports. The build
pulls released private Domainry Go modules through a BuildKit SSH mount. Load
the Domainry key into the local agent first; the key is never copied into an
image layer:

```sh
ssh-add /absolute/path/to/domainry-deploy-key
DOMAINRY_NETWORK_NAME=domainry-local_default \
DOMAINRY_BUSINESS_PROJECT=domainry-local \
docker compose up -d --build
```

If the released modules are already in the host Go module cache but no deploy
key is loaded, assemble the same local runtime image from verified host build
outputs. This fallback copies only the static binary and frontend build into
the image; it does not copy source, the module cache, credentials, or vendor
dependencies:

```sh
mkdir -p /tmp/domainry-monitoring-local-bin
# Apple Silicon / Linux arm64 Docker Engine. Use GOARCH=amd64 for an amd64 engine.
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath \
  -o /tmp/domainry-monitoring-local-bin/domainry-monitoring \
  ./cmd/monitoring-server
GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath \
  -o /tmp/domainry-monitoring-local-bin/domainry-oncall-preflight \
  ./cmd/oncall-preflight
npm --prefix frontend run build
docker build \
  --build-context localbin=/tmp/domainry-monitoring-local-bin \
  --build-context localweb=./frontend/dist \
  -f deploy/private-local/observability/Dockerfile.host-cache \
  -t domainry-monitoring:local .
docker compose -f deploy/private-local/observability/docker-compose.yml up -d --no-build
```

## External on-call delivery

The default `alertmanager.yml` is intentionally `local-only`; it must never be
presented as a staffed notification route. Production or an end-to-end on-call
acceptance uses `docker-compose.oncall.yml` and two files that each contain one
complete HTTPS webhook URL:

```sh
export ALERTMANAGER_PRIMARY_WEBHOOK_URL_FILE=/absolute/secret/path/primary-url
export ALERTMANAGER_FALLBACK_WEBHOOK_URL_FILE=/absolute/secret/path/fallback-url
docker compose \
  -f deploy/private-local/observability/docker-compose.yml \
  -f deploy/private-local/observability/docker-compose.oncall.yml \
  up -d alertmanager
```

The receiver endpoints must accept the standard Alertmanager webhook payload
and return a 2xx response. Put the two endpoints in independent providers,
accounts, or failure domains; using two paths on the same unavailable service
does not provide fallback. The URL files are mounted read-only and are never
copied into the image or printed. A one-shot preflight rejects missing,
non-HTTPS, embedded-credential, or identical URLs before the existing
Alertmanager instance is recreated.

Normal alerts route only to `oncall-primary`. If primary delivery fails,
Alertmanager's own `alertmanager_notifications_failed_total` makes
`DomainryAlertDeliveryFailed` fire; that alert bypasses the primary and goes
only to `oncall-fallback`. Both receivers explicitly set `send_resolved: true`.
The preflight proves configuration safety, not human receipt. Completion still
requires observing one firing and its resolved message in the staffed primary
channel, then forcing a primary 5xx/unreachable response and observing the
delivery-failure firing/resolved lifecycle in the independent staffed fallback
channel. Keep the receiver-side message/event identifiers as acceptance
evidence; a local webhook sink is not sufficient.

Product entry points:

- Domainry Monitor: <http://127.0.0.1:8090/monitor>
- Grafana Trace/Expert view: <http://127.0.0.1:3300/explore>

Domainry Monitor owns capacity, diagnosis, alerts, and runbook navigation. Grafana owns the Tempo trace tree, waterfall, span inspector, service graph, exemplar, and trace-to-logs views; Monitor opens it through server-generated bounded deep links instead of duplicating or embedding the Grafana UI.

Alloy discovers the configured business Compose project plus only the Monitor
Server container from this observability project. It also tails one optional
host Runtime log directory through the same secret-filter/classification/budget
pipeline. Set `DOMAINRY_HOST_LOG_DIRECTORY` to the absolute Runtime log
directory and `DOMAINRY_HOST_LOG_SERVICE_NAME` to its stable service name before
recreating the existing Alloy service; the default empty directory under
`alloy/host-logs` prevents accidental host-wide file discovery. New files start
at their end and Alloy persists positions, so enabling the source does not
backfill an unbounded local history. Prometheus, Grafana, Tempo, Loki, Collector,
Alertmanager, and Alloy infrastructure logs are deliberately excluded from the
product log stream. Secret filtering extends Alloy's pinned Gitleaks defaults
with `alloy/gitleaks.toml`, so JSON fields whose names contain authorization,
cookie, credential, password, secret, or token are replaced with `[REDACTED]`
before Loki ingestion.

All host-published ports bind to loopback by default. Set a strong
`GRAFANA_ADMIN_PASSWORD`. The Compose file deliberately enables
`MONITOR_LOCAL_READ_ONLY=true`; do not make this local stack reachable beyond
a developer machine. A remotely reachable Monitor must disable that switch and
configure `IDENTITY_ENDPOINT`, `IDENTITY_WORKSPACE_ID`, `IDENTITY_ISSUER`,
`IDENTITY_AUDIENCE`, and `IDENTITY_SERVICE_ACCESS_TOKEN`. It must also mount one
durable directory and set an absolute `MONITOR_DATABASE_PATH` inside it. That
SQLite file is Monitor-owned operator state only; the loopback local Compose
intentionally does not create or mount it.

Keep the local Compose read-only. A production deployment may enable recovery
controls only by configuring both `MONITOR_CONTROL_ORIGIN` and
`MONITOR_CONTROL_VERIFICATION_KEY_FILE`; mount the verification key as a
private 32..4096 byte secret and point the origin at the authenticated Runtime
monitoring/ops listener. If either value is missing Monitor fails startup. Do
not expose controls from `MONITOR_LOCAL_READ_ONLY=true`.

The optional AI diagnosis summary is also disabled in the local read-only
stack. In an authenticated deployment, set all three values below or none of
them; partial configuration fails startup:

```sh
MONITOR_AI_DIAGNOSIS_ENDPOINT=https://inference.example/v1/chat/completions
MONITOR_AI_DIAGNOSIS_MODEL=operations-summary-model
MONITOR_AI_DIAGNOSIS_API_KEY_FILE=/run/secrets/monitor_ai_api_key
```

Mount the credential file read-only. Configured inference is rejected when
`MONITOR_LOCAL_READ_ONLY=true`, so an unauthenticated browser cannot spend model
quota. The UI invokes it only when an operator requests a summary; the result
is labeled as inference and never changes deterministic Monitor state.

## Data and retention

- Prometheus raw metrics: 30 days, capped at 10 GB.
- Tempo traces: 7 days.
- Loki logs: 14 days.
- Named volumes survive `docker compose down`; do not use `down -v` unless the
  operator explicitly intends to delete monitoring evidence.

## Tests

Validate configuration without starting a second stack:

```sh
docker compose config --quiet
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules runtime-slo-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules agent-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules integration-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules knowledge-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules scheduler-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules notification-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules data-exchange-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules report-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules audit-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules lifecycle-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules metadata-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules plane-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules library-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules delivery-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules im-rules.test.yml
docker run --rm -v "$PWD/prometheus:/etc/prometheus:ro" \
  -w /etc/prometheus --entrypoint promtool \
  prom/prometheus:v3.15.1 test rules evaluation-rules.test.yml
```

Rule loading is not the alert acceptance gate. Before production use, trigger
at least one target-down and one capacity alert, then verify both firing and
resolved notifications reach a staffed receiver.
