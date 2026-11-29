# Integration Provider capacity and delivery

## Global rate admission

The current value and 20,000-per-minute limit come from the same global rate
bucket used when Provider tasks are claimed. This is Integration's local safety
ceiling, not an upstream vendor quota. Compare it with official quota, runnable
queue age, worker headroom, and 429 outcomes. Raising local admission while the
vendor is throttling only increases retries and dead letters.

## Official provider quota

Official quota is the hottest safely paired usage/limit observation returned by
Google Cloud Monitoring. Per-user limits and unmatched series are excluded.
Unavailable credentials, failed monitoring queries, or usage without a matching
limit remain unknown, never zero. `not_configured` is a deployment choice; an
unknown configured signal requires checking quota credentials, service filters,
visibility lag, and the Cloud Monitoring API.

## Provider worker capacity

The limit is the real bounded Provider execution pool: 32 slots in standalone
SaaS and 64 slots in embedded Runtime's recovery plus push lanes. Current is the
count of live, unexpired Provider task leases. Full slots are only actionable
when queue depth or age grows; inspect upstream latency and connection-level
serialization before adding concurrency.

## Provider run queue

Queue depth contains ready-due, failed-due, and expired-processing state runs.
The oldest age comes from the earliest runnable due time. A non-converging state
means an expired processing lease or a dead-lettered run exists. Inspect retry
attempts and the linked Provider trace before redrive; do not bulk-redrive while
the dependency is still throttling or unavailable.

## Provider outcomes and rate limits

The degraded dependency state is based on durable terminal failures,
dead-lettered runs, and verified five-minute Google HTTP 429, Gmail project/user
rate-limit, or Feishu rate-limit windows. Compare background and foreground
pressure in the source snapshot, then use trace evidence to locate the provider,
operation, latency, and bounded error code without exposing credentials or
payloads.

## Provider delivery SLO

The five-minute 99% objective counts terminal Provider invocations only:
`succeeded` is good and `failed` is bad. Running/reconciling work and management
connection probes are excluded. Diagnose the bad outcomes by Provider trace and
rate-limit evidence; do not classify uncertain or in-flight work as success.
