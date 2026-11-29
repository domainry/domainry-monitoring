# Audit event append monitoring

## Ownership boundary

Audit owns the append-only `_audit_events` table and synchronous append
boundary. Lifecycle owns policy `audit.evidence.v1`, cleanup jobs, archive
artifacts, purge progress, deletion replay, and legal holds. Diagnose archive,
retention, and legal-hold backlog under the Lifecycle owner; do not infer it
from Audit event age or create a second Audit archive queue.

## Audit event storage

`audit.event_storage.current` is the exact logical UTF-8/JSON content bytes
recorded atomically with each event. It is not the database file size, index
size, or filesystem usage. `audit.event_count` shows durable rows and their
five-minute arrival rate.

The missing-limit alert means the host has no Audit-specific storage quota.
Use Runtime database/disk capacity for immediate physical risk. Add a true
owner-specific admission or quota contract before publishing a limit; do not
substitute the total database file size.

## Append persistence

`audit.persistence` measures calls through all four real append paths:
ordinary, transactional, prepared, and prepared-within-transaction. It records
only outcome and duration in a bounded five-minute window.

1. Open the originating mutation trace and the Audit append span.
2. Determine whether validation failed before SQL, the insert failed, or an
   exact idempotent replay conflicted.
3. For transactional append, inspect the enclosing business transaction and
   compensation path; a successful Audit statement can still be rolled back
   by its host transaction.
4. Fix the source condition and retry only through the original idempotent
   business command.

## Append success SLO

`audit.append_success` has a 99.9% objective. A success means the Audit append
boundary returned successfully; transactional durability still follows the
host transaction's commit. A failure may cause mandatory mutations to fail
closed or enter compensation, so this alert is critical.

Do not retry by directly inserting `_audit_events`. Verify the original
command result, its idempotency key, and compensation evidence before replay.
