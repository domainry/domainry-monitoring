# Embedded library observability runbook

Foundation, Connector SDK, Connectors, Tools, and ORM are libraries inside a
real host process. They do not own listeners, deployments, service discovery,
or Prometheus targets. Start from the alert's `service_name`, `instance`,
`library`, and `operation` labels; never look for a separate library service.

The bounded library operations are currently:

- `connectors/call`: the frozen Connector SDK adapter boundary;
- `tools/invoke`, `tools/reconcile`, and `tools/inspect_outcome`: authorized
  handler execution only, excluding rejected discovery, authorization, and
  malformed-input requests;
- Foundation-owned code may add only code-constant operations through the same
  collector.

ORM is deliberately observed at the host SQL driver boundary instead of being
double-counted as a generic library operation. Use the `domainry_runtime_db_*`
histograms and `SQL <operation>` spans. Table names, queries, provider keys,
tenant IDs, resource IDs, arguments, and payloads are not metric labels.

## Cardinality budget

`DomainryLibraryTelemetrySeriesDropped` means the process-wide 256-series
budget was exhausted. Open the `Domainry Embedded Libraries` Grafana dashboard
and identify recently introduced `library`, `operation`, or `outcome` values.
Only the closed libraries and outcomes plus code-owned operation constants are
valid. Dynamic tool names, provider names, routes, tables, tenants, and IDs are
instrumentation defects, not a reason to raise the budget first.

After correcting the source, restart the affected host once to clear its
process-local collector, then confirm the dropped-series counter remains flat
and normal operation series resume. Do not start a second host instance just to
clear the counter.

## Sustained operation failures

`DomainryLibraryOperationFailureRatioHigh` requires at least 20 operations in
five minutes, more than 5 percent operational failures, and five minutes of
sustained breach. `invalid`, `denied`, and `conflict` are excluded because they
usually describe caller or policy outcomes rather than infrastructure failure.

1. Use the alert labels to select the exact host, library, and operation in the
   `Domainry Embedded Libraries` dashboard.
2. Open Domainry Monitor Traces for that host and time window, then follow the
   bounded Grafana Tempo link. Library spans carry only `domainry.library`,
   `domainry.operation`, and `domainry.outcome`; child HTTP or SQL spans locate
   the failing dependency.
3. For `connectors/call`, separate `rate_limited`, `unavailable`, `timeout`, and
   `uncertain`. Check the provider dependency and its documented retry or
   reconciliation policy; never blindly retry an uncertain write.
4. For Tools, distinguish `invoke`, `reconcile`, and `inspect_outcome`. Inspect
   the source-owned handler and its child connector/SQL spans. Authorization or
   input rejection is not included in this alert.
5. For ORM symptoms, use the SQL panels and traces. Repair the database,
   connection pool, lock contention, or migration owner; do not add an ORM
   target or a second ORM metrics endpoint.

Resolve only after the failure ratio falls below 5 percent for the same bounded
series and the corresponding traces show successful terminal outcomes.

## No fake targets

Prometheus scrapes the host process once. `domainry-foundation`,
`domainry-connectors`, `domainry-tools`, and `domainry-orm` must never appear in
`prometheus/targets/domainry.json` as services. Adding such targets produces
permanent `TargetDown` noise because those libraries have no listener and also
splits one process's evidence across invented topology.
