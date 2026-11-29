# Runtime SLO runbook

## HTTP error-budget burn

1. Confirm the affected templated routes and status classes in Domainry Monitor.
2. Open a bounded error Trace from the alert window; inspect dependency and DB spans without exposing payload or SQL.
3. Check readiness, DB pool wait, migration compatibility, capacity rejection, and dropped telemetry.
4. Stop retry amplification before changing limits. After the fix, verify both burn windows recover and record consumed budget.

## Migration blocked

1. Confirm `/ready` is unavailable and inspect `domainry_runtime_migration_compatible` and `domainry_runtime_migration_pending`.
2. Match the deployed Runtime version to the expected schema range. Never bypass compatibility checks.
3. Follow the migration and backup owner recovery procedure; do not perform destructive rollback without verified backup evidence.

## Telemetry cardinality drop

1. Inspect `domainry_runtime_telemetry_dropped_series_total` by bounded signal.
2. Remove newly introduced workspace, user, record, raw path, URL, request, or payload labels.
3. Do not hide an unbounded label by only increasing the budget; verify series count stabilizes and drops stop.

## Database pool saturation

1. Compare in-use, max-open, idle, wait count, and wait duration for the same instance and window.
2. Use stable operation names and exact traces to distinguish slow queries from connection or dependency failure.
3. Increase the application pool only after proving database-side connection headroom; then verify latency and availability recover together.

## Worker retry and dead letter

1. Compare retry, dead-letter, lease-lost, queue depth, and oldest age for the same owner.
2. Use Trace ID for calls and the owner execution identity for durable state; never copy payload or credentials into the incident.
3. Limit retry amplification first. Redrive must retain the original idempotency and owner execution identity and create a new handling Trace.
4. Verify completion throughput exceeds arrival rate and backlog converges after recovery.

## Backup and restore evidence

1. A negative backup or restore-drill age means evidence is missing, not healthy.
2. Resolve backup alerts only with a verified job, checksum/result, region, and owner; do not alter timestamps manually.
3. A restore drill must record target, RPO/RTO, integrity result, and test-environment disposal.
4. Keep migration, backup, and restore alerts active together until every signal is current and healthy.
