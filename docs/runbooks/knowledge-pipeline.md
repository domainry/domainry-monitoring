# Knowledge ingest, index, search, and capacity

## Shared worker capacity

Knowledge does not run independent ingest and index pools. One document
supervisor claims at most eight durable page/document jobs and executes them
with eight bounded goroutines. `ingest_workers` and `index_workers` therefore
publish the same live lease count and the same limit; their separate keys link
the two business queue views to one physical pool. Do not add the limits
together. If the pool is full, first compare ingest/index depth and oldest age,
then inspect storage and provider latency before increasing concurrency.

## Ingest and security scan

The ingest queue contains runnable document jobs whose security scan has not
completed. A non-converging state means a lease expired, a recent ingest stage
failed, or the scanner rejected content. A rejection is a security decision,
not a transient capacity failure: verify the scanner result and document hash;
never bulk-retry rejected content. For transient scanner/storage failures,
confirm the dependency is healthy before using the bounded retry control.

## Index pipeline

The index queue contains runnable page-projection jobs plus clean document jobs
waiting for parse, remote put, index observation, reindex, or cleanup. Depth
excludes live leases and future backoff, while oldest age starts from the
durable page/document update that created runnable work. Expired leases or
recent failed terminal document states make the queue non-converging. Use the
linked trace and bounded error code to distinguish projection, provider write,
index observation, and cleanup failures.

## Object storage

The standalone file implementation reports real filesystem-volume used bytes
and total bytes. Current usage includes other files on the same volume; it is a
safe exhaustion signal, not a claim that all used bytes belong to Knowledge.
An embedded or remote object store without a trustworthy capacity API remains
unknown. Check free space, retention, backup evidence, and filesystem health
before deleting data or changing limits.

## Opaque provider capacity

The current Knowledge provider contract exposes search/document behavior but
does not expose model quota, model concurrency, vector count, vector bytes, or
vector service limits. Configured `model` and `vector` capacity therefore stays
unknown rather than becoming a fabricated zero. Add a source-owned provider
capacity contract before using those values for autoscaling or admission.

## Model and vector dependencies

Model and vector dependency state is based on actual provider-call outcomes in
the five-minute process window. No call means unknown, not healthy. Calls with
verified errors produce a degraded state and error ratio; average latency is
also exported. A successful provider call cannot prove upstream quota or vector
capacity, so dependency health does not turn the corresponding capacity signal
into known.

## Index completion SLO

The five-minute 99% objective counts recent terminal document states: `ready`
is good and `failed` is bad. Queued, scanning, indexing, deleting, and future
retry work is not mislabeled as success. Correlate a breach with ingest/index
queue state and the exact processing stage before retrying.

## Search latency SLO

The five-minute 95% objective counts top-level Knowledge searches. A successful
search completed within two seconds is good; an error or a slower completion is
bad. Nested provider calls are not double-counted as user searches, but they are
recorded separately for dependency diagnosis. Compare search SLO with provider
latency/error ratio and the linked trace waterfall.
