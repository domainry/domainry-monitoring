# Metadata definition projection

## Ownership boundary

Metadata owns the shared definition read model, immutable version history,
localized-text projection, and projection integrity checks. Object, Workflow,
Report, Scheduler, Agent, Lifecycle, and other modules remain semantic owners
of the definitions they publish. Repair starts at that source owner; never edit
`_definitions` or `_definition_versions` to make a dashboard green.

## Projection lag

`metadata.projection_lag` contains active catalog rows for which a newer
immutable version already exists. The oldest age begins at the first such newer
version. A definition that has not changed for months is not lagging merely
because its `updated_at` is old.

The current SDK does not publish an expected external revision before sync, and
Metadata has no background projection worker. Therefore Monitor does not invent
arrival/completion rates, drain ETA, or a time-since-refresh threshold. A failed
startup projection may terminate Runtime and is also covered by target/process
availability.

1. Identify the source owner and source ID from the authorized definition
   detail; do not add either as metric labels.
2. Compare the current version with the newer immutable version and the source
   owner's published revision.
3. Fix the source compiler, schema conflict, or transaction failure.
4. Retry through the normal source-owner synchronization path and confirm lag
   depth returns to zero.

## Catalog integrity drift

`metadata.projection_integrity` compares every current catalog row with its
referenced immutable version using installation, owner, kind, definition key,
version ID, schema version, schema hash, and exact stored payload. Any mismatch
is drift and degrades Metadata immediately.

Inspect database and projection traces for unauthorized direct writes or a
broken transaction boundary. Re-run the authoritative projection after the
cause is fixed. Do not delete immutable history or patch current rows manually.

## Projection failures

`metadata.persistence` and `metadata.projection_success` use the same bounded
five-minute window of actual source-snapshot and localized-text projection
calls. They do not count definition reads, business publication APIs, static row
age, or fabricated background work. A failed call leaves its transaction
uncommitted, so the last committed catalog may remain readable.

Trace the originating owner call, separate validation/version conflicts from
database failures, fix the owner payload or persistence boundary, and retry the
same authoritative projection. Confirm both the failure window and any
lag/integrity signal clear.
