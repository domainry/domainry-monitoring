# Data Exchange jobs, concurrency, and artifacts

## Background worker capacity

The background job processor claims and processes jobs sequentially. Its exact
limit is one; `WorkerConfig.BatchSize` only controls how many jobs it may process
consecutively in a tick. Current usage is the live lease owned by that background
worker. Unknown availability means the configured loop is not running and must
not be read as zero usage. Inspect Runtime worker lifecycle and cancellation
before restarting the single service instance.

## Total execution concurrency

`execution_concurrency` counts every non-expired durable running lease,
including request-inline export materialization. The current host contract has
no admission ceiling for those inline executions, so no limit is exported and
Monitor raises a warning after the omission persists. Do not substitute HTTP
server concurrency, database pool size, or worker batch size. Add a real shared
execution admission contract before using this signal for autoscaling.

## Artifact storage

`artifact_storage` sums the authoritative `content_bytes` stored with every
Data Exchange source/result chunk. The explicit byte column avoids dialect-
dependent text-length functions and includes in-progress content. The host
currently exposes no Data Exchange-specific database or storage quota, so the
limit remains absent and Monitor warns. A future limit must come from the same
storage owner that rejects writes; database connection count is unrelated.

## Job recovery queue

The `job` queue includes queued work (including delayed retries), expired
running leases, and terminal failed/dead-letter jobs. Live healthy leases are
execution current, not backlog. Oldest age starts at job creation; arrival and
completion are five-minute durable rates. `not_converging` means an expired
lease or dead letter remains, while `growing` means arrivals exceed terminal
completions. Inspect the oldest job's bounded error and trace, repair its source
provider, then redrive.

## Job completion SLO

The five-minute 99% objective uses durable terminal job state: `completed` is
good and terminal `failed` is bad. Cancelled jobs are excluded. A breach should
be correlated with queue age and the relevant import/export provider trace;
raising batch size cannot fix a deterministic provider or artifact failure.

