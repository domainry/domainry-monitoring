# Domainry Runtime observability and SLO contract

Domainry Monitor owns this Runtime SLO contract, its Prometheus rules, Grafana
expert dashboard, and linked runbooks. Runtime owns the measurements; Plane
only generates deployment wiring and does not carry a second rule set.

## Bounded signals

Metrics may use only bounded dimensions such as `service`, `method`, templated
`route`, `status_class`, `outcome`, `state`, `kind`, `signal`, and `owner`.
Workspace, user, record, raw URL, provider endpoint, request, trace, and payload
identities are forbidden metric labels.

## Initial objectives

| SLI | Objective | Window |
| --- | --- | --- |
| Runtime HTTP availability | 99.9% non-5xx requests | 30 days |
| Critical mutation p95 | at most 500 ms | 30 days |
| Query p95 | at most 1 s | 30 days |
| Oldest runnable queue item | p95 at most 30 s; maximum 5 min | 30 days |
| Durable operation completion | 99.0% within its business deadline | 30 days |

Availability excludes `/live`, `/ready`, `/startup`, and `/metrics`. The
99.9% availability budget uses multi-window burn alerts: page at 14.4x across
5m and 1h; ticket at 6x across 30m and 6h. Maintenance suppresses delivery,
not samples, and never suppresses migration, backup, dead-letter, lease-loss,
data-integrity, or security failures.

## Evidence navigation

Start with the Domainry Monitor overview and deterministic diagnosis. Use its
bounded Grafana links for the Runtime dashboard, exact Tempo trace, and
trace-correlated Loki logs. Request IDs remain local lookup keys; W3C Trace ID
is the cross-service identity; owner execution IDs remain durable business
identities and never replace either tracing or idempotency.

The executable rules are in
`deploy/private-local/observability/prometheus/runtime-slo-rules.yml`; the
expert dashboard is provisioned from
`deploy/private-local/observability/grafana/provisioning/dashboards/json/runtime-overview.json`.
