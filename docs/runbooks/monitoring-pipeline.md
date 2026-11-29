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
