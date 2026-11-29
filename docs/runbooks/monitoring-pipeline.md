# Monitoring pipeline

## Backend down

Business traffic must continue when Prometheus, Tempo, Loki, or Domainry
Monitor is unavailable. Mark only the affected signal backend unavailable and
inspect its named volume, health endpoint, and container restart history.

## Trace export

Inspect Collector exporter queue size, retry failures, Tempo readiness, and
network connectivity. Do not disable backpressure by making business requests
wait on trace export.

## Trace drop

Check memory-limiter refusals, oversized traces, tail-sampling capacity, and
high-cardinality attributes. Sensitive payload attributes must be removed, not
retained to simplify diagnosis.

## Notification

Verify the primary receiver credential and endpoint, then exercise the
fallback route. Record evidence for both firing and resolved deliveries.

## Backend query

Use the bounded `backend` and `operation` labels to identify Prometheus,
Alertmanager, Tempo, or Loki. Confirm the backend health endpoint and query
limits, then inspect Domainry Monitor's own Trace. Keep the affected evidence
`unknown` or `unavailable`; never replace a failed query with a zero value.

## Retention capacity

Compare current TSDB block bytes with the configured 10 GB retention budget
and its recent growth. Remove only expired data through the backend's retention
policy. Do not delete named volumes or current incident evidence. If the
steady-state working set legitimately exceeds the cap, resize the one volume
or revise retention with an explicit capacity calculation.
