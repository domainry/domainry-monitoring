# Scheduler capacity, recovery, and completion

## Pending admission

`pending_limit` uses the same Runtime-scoped `leased + retrying` count and
configured maximum as Scheduler's transactional trigger-admission guard.
Current therefore means admitted unfinished runs, not schedule definitions or
the number returned by one scan. Check utilization, headroom, oldest pending
age, and five-minute arrival/completion rates together. If completion trails
arrival, diagnose the executor and recovery queue before raising the limit;
raising it only stores more unfinished work.

## Worker capacity

One Scheduler worker generation dispatches the rows returned by `Tick`
synchronously. Its executable concurrency is exactly one. Worker batch size is
only the maximum number scanned in a tick and must never be shown as capacity.
`worker_slots` current counts live leases owned by this process, while its limit
is one. Unknown availability means the configured worker is not actually
running; it must not be treated as zero usage or free headroom. Verify worker
lifecycle, cancellation, and the oldest lease before restarting the one service
instance.

## Run recovery queue

The run queue is recovery work: every retrying run, expired lease, and
unresolved dead letter. Its oldest age begins at the durable run creation time;
arrival and completion are five-minute durable rates. `not_converging` means a
lease expired or a dead letter remains, while `growing` means arrivals exceed
terminal completions. Inspect the run's bounded error code and linked trace,
then confirm the downstream owner is healthy before redrive. Do not bulk
redrive while the executor is still degraded.

## Executor

The required executor dependency records actual downstream dispatch calls.
Failures include transport errors and responses without the durable receipt
required for Scheduler to accept a run. Error ratio and mean latency use a
bounded five-minute in-process window; raw errors, target URLs, run IDs, and
payloads are never metric dimensions. Follow the trace waterfall to the
downstream owner and repair that owner before increasing Scheduler capacity.

## Run completion SLO

The five-minute 99% completion objective is built from durable terminal
evidence: `succeeded` updates are good and `failed_at` dead-letter transitions
are bad. Leased, retrying, cancelled, and future scheduled work are excluded.
A redriven run may contribute one prior bad terminal event and a later good
event, which preserves the real operator-visible failure instead of rewriting
history. Correlate a breach with executor errors and recovery queue age.
