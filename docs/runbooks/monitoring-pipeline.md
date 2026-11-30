# Monitoring pipeline

## Backend down

Business traffic must continue when Prometheus, Tempo, Loki, or Domainry
Monitor is unavailable. Mark only the affected signal backend unavailable and
inspect its named volume, health endpoint, and container restart history.

## Trace export

Inspect Collector exporter queue size, retry failures, Tempo readiness, and
network connectivity. Do not disable backpressure by making business requests
wait on trace export.

The pinned Collector exports Prometheus names without the counter type suffix.
Use `otelcol_exporter_queue_size` / `otelcol_exporter_queue_capacity` for
headroom and `otelcol_exporter_enqueue_failed_spans` or
`otelcol_exporter_send_failed_spans` for loss. Rules ending those names in
`_total` do not match this deployment.

For a controlled local fault drill, keep the same Collector instance and set
`OTEL_EXPORTER_QUEUE_SIZE=1` only while Tempo is stopped. Send bounded synthetic
error traces, verify `DomainryCollectorExportQueueSaturated` reaches
Alertmanager while business `/ready` remains successful, then start Tempo and
recreate that same Collector without the override. Completion requires queue
`0/4096`, Tempo `up=1`, and no active fault-drill alert. Never leave the
one-entry override in a normal deployment.

## Trace drop

Check memory-limiter refusals, oversized traces, tail-sampling capacity, and
high-cardinality attributes. Sensitive payload attributes must be removed, not
retained to simplify diagnosis.

Receiver rejection is exposed as `otelcol_receiver_refused_spans`; malformed
or otherwise failed receiver input is `otelcol_receiver_failed_spans`. Queue
enqueue failure is exporter loss and is covered by the trace-export alert even
when the OTLP receiver originally accepted the request.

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
