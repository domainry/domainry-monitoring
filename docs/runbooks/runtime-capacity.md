# Runtime capacity

## Process concurrency

Compare `current`, `limit`, `headroom`, utilization, rejected requests, and
request duration for the same window. A high ratio with rising latency means
the process ceiling is real pressure; a high ratio with healthy latency may
mean the configured limit is too low. Do not increase the limit until database
pool and downstream headroom are known.

## Database pool

Compare in-use connections with max-open, then inspect wait count/duration,
query latency, dependency errors, and the exact slow traces. Increasing the
pool without database-side connection headroom can move the failure into the
database.
