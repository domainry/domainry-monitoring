# Report snapshots and exports

## Ownership boundary

Report owns `_report_snapshots`, synchronous snapshot refresh orchestration,
and the call that submits a governed export. Data Exchange owns every durable
export job, execution lease, chunk byte, artifact, download, and terminal
completion after submission.

Do not compare or add `report.*` snapshot values to Data Exchange job values.
For final export backlog/capacity inspect `data_exchange.job`,
`data_exchange.execution_concurrency`, `data_exchange.artifact_storage`, and
`data_exchange.job_completion`.

## Snapshot concurrency

`report.snapshot_concurrency.current` counts non-expired durable `refreshing`
leases. Refresh executes synchronously inside the request; there is no Report
background worker and the two-minute lease is not a worker-slot limit.

The missing-limit alert means the current code has no shared source-owned
admission ceiling. Check HTTP in-flight capacity and slow refresh traces for
impact, then add a real Report admission controller before configuring a
limit. Never use HTTP server concurrency or a batch size as a substitute.

## Snapshot recovery

The recovery depth is failed snapshots plus `refreshing` rows whose lease has
expired. A healthy live lease is excluded. Report has no automatic recovery
worker: retry the snapshot refresh with the same idempotency key after the
underlying source query, authorization, version-fence, or terminal commit
problem is fixed.

1. Open the oldest Report snapshot trace from Monitor.
2. Separate query/source-version failures from terminal transaction failures.
3. Verify the original caller still has `report.snapshots.refresh` and the
   required data permissions.
4. Retry with the same idempotency key; confirm the durable row becomes
   `succeeded` and the recovery depth falls.

## Export ownership and dependency

`report.data_exchange` measures only actual `ExportGateway` calls. A degraded
state means Report could not submit to Data Exchange; it does not mean that an
already accepted export later failed.

Inspect the Report submission trace first. If a job ID was returned, switch to
the Data Exchange owner page and its job trace. If no job was returned, inspect
the Runtime Report export host and Data Exchange enqueue transaction.

## Export submission SLO

`report.export_submission` is a five-minute, 99% submission objective. Success
means Data Exchange accepted/prepared the export; final completion is measured
only by `data_exchange.job_completion`. Do not mark an accepted submission as
failed merely because asynchronous execution is still running.

## Snapshot completion SLO

`report.snapshot_completion` uses Report-owned `terminal_at`: `succeeded` is
good and `failed` is bad. Refreshing rows are excluded until terminal. When the
alert fires, correlate error codes and traces for the same time window, repair
the source or terminal boundary, then retry failed rows idempotently.
