# Agent capacity and completion

## Workspace admission

The reported value is the hottest workspace bucket, and the limit is the same
per-workspace limit used by Agent admission control. Compare queue depth, oldest
age, arrival rate, completion rate, and worker headroom. Do not sum independent
workspace limits into a fictitious global capacity. If one workspace is hot but
workers have headroom, inspect that workspace's workload shape; if workers are
also full, resolve worker or downstream pressure first.

## Worker slots

Worker capacity compares live leased work with the number of workers that
actually started. Full slots alone are not a fault: the root problem is full
slots together with a growing or ageing queue. Inspect the oldest Agent trace,
model latency, tool latency, and retry state before increasing concurrency.
Increasing workers without database and model headroom only moves saturation.

## Model budget

The value is the hottest active conversation across enforced input-token,
output-token, duration, and known cost budgets, including active reservations.
Unknown price or incomplete ledger evidence is reported as unknown, never zero.
Inspect the trace and work ledger to determine which budget dimension is hot;
then fix prompt/tool growth or explicitly change the product budget.

## Task queue

A stalled queue has work older than five minutes and is not completing faster
than it arrives. Separate queued, retry-scheduled, approval, confirmation, user
input, and reconciliation waits in the Agent evidence. Expected human waits are
not worker starvation; repeated retry/reconciliation waits usually indicate a
model, tool, or uncertain-provider failure. Use the linked trace before retrying.

## Task completion

The five-minute completion SLO counts successful conversation and background
task completions as good. Failed, cancelled, rejected, no-result, manual-review,
and dead-letter terminal states are bad. Inspect the bad terminal-state mix and
linked traces; do not hide the breach by treating unresolved work as success.

## Model dependency

Confirm whether the model is configured and whether its runtime worker is
actually ready. Check provider connectivity, credentials, throttling, and model
latency in the trace. A missing configuration is a deployment decision and is
shown as not configured; unavailable means a configured dependency cannot serve.
