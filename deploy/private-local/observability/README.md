# Domainry Monitor local observability

This directory owns one local Domainry Monitor stack. It is deliberately
separate from the business Compose lifecycle and joins the existing business
network only to scrape and collect telemetry.

## Topology

- Domainry Monitor Server: `http://127.0.0.1:8090`
- Domainry Monitor ops listener: internal-only `domainry-monitoring-server:8093`
- Grafana expert console: `http://127.0.0.1:3000`
- Prometheus: `http://127.0.0.1:9090`
- Alertmanager: `http://127.0.0.1:9093`
- Alloy diagnostics: `http://127.0.0.1:12345`
- Tempo, Loki, and the OTel Collector publish no host port.

The Domainry Monitor Server remains the product surface for overview, capacity,
alerts, and diagnosis. Grafana Tempo is the Trace tree, waterfall, span
inspector, service graph, exemplar, and trace-to-logs surface.

## Start

Start exactly one business stack and one local Plane instance first. Ensure the
Runtime ops listener is reachable as `domainry-runtime:8083` on the shared
network; the fixed local Plane listener is scraped through
`host.docker.internal:8283`, and the one fixed standalone IM listener through
`host.docker.internal:8092`. Edit `prometheus/targets/domainry.json` only when
the deployment uses different stable service names. The build
pulls released private Domainry Go modules through a BuildKit SSH mount. Load
the Domainry key into the local agent first; the key is never copied into an
image layer:

```sh
ssh-add /absolute/path/to/domainry-deploy-key
DOMAINRY_NETWORK_NAME=domainry-local_default \
DOMAINRY_BUSINESS_PROJECT=domainry-local \
docker compose up -d --build
```

Product entry points:

- Domainry Monitor: <http://127.0.0.1:8090/monitor>
- Grafana Trace/Expert view: <http://127.0.0.1:3000/explore>

Domainry Monitor owns capacity, diagnosis, alerts, and runbook navigation. Grafana owns the Tempo trace tree, waterfall, span inspector, service graph, exemplar, and trace-to-logs views; Monitor opens it through server-generated bounded deep links instead of duplicating or embedding the Grafana UI.

All host-published ports bind to loopback by default. Set a strong
`GRAFANA_ADMIN_PASSWORD`. The Compose file deliberately enables
`MONITOR_LOCAL_READ_ONLY=true`; do not make this local stack reachable beyond
a developer machine. A remotely reachable Monitor must disable that switch and
configure `IDENTITY_ENDPOINT`, `IDENTITY_WORKSPACE_ID`, `IDENTITY_ISSUER`,
`IDENTITY_AUDIENCE`, and `IDENTITY_SERVICE_ACCESS_TOKEN`.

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
