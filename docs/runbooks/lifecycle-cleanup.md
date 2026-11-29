# Lifecycle cleanup and governance

## Ownership boundary

Lifecycle owns retention policy execution, legal holds, archive and purge
decisions, cleanup jobs, cleanup leases, and the local cleanup worker. Audit
owns immutable compliance events and exact event storage. Do not infer cleanup
health from Audit event volume or add Lifecycle job counts to Audit capacity.

## Cleanup worker capacity

Runtime schedules one Lifecycle cleanup tick every five minutes. The exact
capacity is one serial worker slot. `JobLimit` and `BatchSize` bound work inside
that tick; neither creates parallel execution lanes.

An occupied alert lasting two minutes means the current tick is long-running,
not that capacity is permanently exhausted. Open its trace and inspect which
owner cleanup handler, archive write, purge, or artifact cleanup step is slow.
An unknown signal means no tick has completed within eleven minutes, including
the period before the first tick. Verify Runtime loop health and provider
freshness before treating current usage as zero.

## Cleanup recovery queue

The queue contains pending, paused, failed, and running jobs whose lease has
expired. A running job with a live lease is deliberately excluded. The oldest
age is based on durable job creation, and arrival/completion rates use the same
five-minute window shown in Monitor.

1. Open the oldest Lifecycle cleanup trace and identify its policy and source
   owner without copying IDs into metric labels.
2. Check whether a legal hold intentionally blocks purge. An active hold is a
   governance fact, not an incident by itself.
3. For an expired lease, verify no original worker still owns the fencing token
   before allowing the normal claim path to recover it.
4. For a failed job, repair the owner handler, archive/blob boundary, or purge
   dependency, then retry through Lifecycle so checkpoint and fencing rules are
   preserved.
5. Confirm terminal throughput rises and backlog/oldest age falls.

Never update `_lifecycle_cleanup_jobs` directly and never bypass legal-hold or
archive checks to reduce the dashboard depth.

## Legal holds

`lifecycle.legal_holds.current` is the exact active hold count at observation
time. It has no configured capacity ceiling and therefore does not alert merely
because holds exist. Use it to explain intentionally retained data and cleanup
decisions; investigate only when the hold itself is unauthorized or stale.

## Cleanup completion SLO

`lifecycle.cleanup_completion` is a five-minute, 99% objective over durable
terminal job states: `succeeded` is good and `failed` is bad. Pending, paused,
and running jobs are excluded until terminal. When breached, correlate the
failed terminal rows with traces from the same window and retry through the
fenced Lifecycle worker after the root cause is fixed.
