# OTel trace security boundary

Domainry treats the Collector's `transform/sanitize` and `filter/drop-span-events` processors as the final trace egress boundary before Tempo.

- Resource and Span attributes are deny-by-default. Only the explicit keys in `collector.yml` survive.
- Span events are removed because event names, exception messages, stack traces, prompts, tool results, and payload fragments are not a safe operational contract.
- Span status messages and trace state are cleared. Error classification stays in the bounded `error.type` and `domainry.error.*` attributes.
- Incoming Span names are replaced with `operation`, then optionally with an allowlisted stable operation field. Raw SQL, URLs, prompts, and payloads must never be used as operation keys.
- Retained attribute values are truncated to 256 bytes. Low-risk numeric evidence such as token counts, cost, first-token latency, attempt, and queue wait may be retained when known.
- Link trace/span identifiers may carry asynchronous causality. Link attributes are not a content channel: producers must put the stable `domainry.execution_id` on the Span and must not attach input/output to links.
- Owner business details remain in the Owner product. Monitor URLs carry only bounded owner/service/execution identifiers; raw input/output is never placed in a URL.

Any future attribute requires an explicit allowlist change, an architecture test update, and a review of whether Grafana Tempo may display it without another permission check.
