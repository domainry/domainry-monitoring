# Evaluation run capacity, outcomes, and traces

## Execution slot

The evaluator intentionally executes one case/repetition/Agent arm at a time
to preserve counterbalanced adjacency and avoid load bias. `current / 1` is the
real in-process execution-slot usage. A full slot while the run plan converges
is normal and must not page an operator. Do not add concurrency merely to make
the capacity card look less utilized; changing concurrency changes the frozen
benchmark method.

## Model-call and cost budgets

The model-call and cost limits are the per-attempt frozen budget multiplied by
the exact number of planned attempts. Current values are evaluator-owned usage
from completed observations, not Agent self-reported quota guesses. Near-limit
alerts mean the suite is consuming its declared ceiling. Inspect attempt and
model-call spans for retries and failures; do not silently raise a sealed
budget during a run.

## In-memory run plan

`run_plan` is the remaining nested-loop schedule for the current process. Its
completion rate uses a bounded five-minute window and its oldest age starts
when the suite begins. It is not a database queue and cannot survive process
exit. `not_converging` means the CLI aborted with attempts remaining. Preserve
the output and trace evidence, fix the root failure, and start a new exclusive
artifact root; there is no worker lease to redrive.

## Run outcomes

An attempt is good only when the Agent completed, the result was accepted, and
the independent verifier passed. Agent failure, cancellation, rejection, or a
verifier failure is bad. `unavailable` is stricter: the runner itself aborted
before the frozen plan finished. Start with the failed attempt span, then its
model-call children, error code, bounded logs, and retained evidence. Prompt
and response bodies are deliberately absent from telemetry.

## Attempt success SLO

The cumulative 99% input covers completed attempts in the current suite. The
central alert waits for at least two attempts; it is a benchmark outcome signal,
not a production request SLO. A quality failure remains bad even when the CLI
and model provider were technically available because release gating depends
on the accepted independently verified outcome.

## Trace tree

Grafana Tempo is the expert trace surface. A record or replay run forms
`evaluation.run → evaluation.attempt → evaluation.model_call`. Spans contain
only bounded operation/outcome fields, model identity, tokens, cost, and error
code. They never contain prompts, completions, credentials, case or Agent IDs,
or workspace paths. Use the tree to distinguish runner abort, Agent outcome,
model retry, latency, and budget consumption without rebuilding a second trace
viewer in Monitor.

## Catalog boundary

The current evaluator is an exclusive-output CLI, not a service. Monitor owns
these alert rules, but the local target list deliberately has no static
`domainry-evaluation` entry: such a target would be down whenever no benchmark
is running. The source-owned Provider becomes scrapeable only when a real
Runtime or evaluation service owns its lifecycle and registers the State as
the `evaluation` module. Catalog registration must happen at that boundary,
not by pretending the CLI is always online.
