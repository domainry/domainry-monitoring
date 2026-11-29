# Notification capacity, recovery, and delivery

## Provider quota

`provider_quota` is deliberately unknown while the Delivery Gateway exposes no
paired upstream usage and limit contract. Notification's local batch size,
delivery frequency policy, and currently executing lease count are different
resources and must not be relabelled as provider quota. Treat this alert as a
missing upstream observability contract: add bounded provider usage/limit facts
at the Gateway boundary before attempting quota-based admission or scaling.

## Worker capacity

Embedded Notification runs inbox materialization and channel-plan delivery as
two independent serial lanes, so its exact limit is two. Standalone Notification
uses one loop that runs publication, inbox, and delivery sequentially, so the
relevant durable-processing limit is one. Current usage counts only live leases
owned by the local worker identity. Batch size is a scan bound, not concurrency.
Unknown availability means at least one configured lane is not actually running;
inspect Runtime worker lifecycle and cancellation before restarting the single
service instance.

## Delivery recovery queue

The `delivery` queue is a single operator view over durable inbox-event and
channel-plan recovery work. Depth includes queued work, expired processing
leases, and failed dead letters. Oldest age starts at durable creation time;
arrival and completion are five-minute work-unit rates. `not_converging` means
an expired lease or dead letter remains, while `growing` means arrivals exceed
terminal completions. Inspect the oldest item's bounded failure evidence and
trace, repair the owning dependency, then redrive. Do not bulk redrive while
the provider is still degraded.

## Delivery provider

The required `provider` dependency records calls that actually reach the
Delivery Gateway. Template rendering, policy rejection, and local claim errors
are excluded because they have different owners and remedies. Error ratio and
mean latency use a bounded five-minute in-process window without recipient,
event, plan, URL, or payload metric dimensions. Use the linked trace waterfall
to identify the failing Gateway or downstream provider.

## Delivery completion SLO

The five-minute 99% objective uses durable channel-plan terminal evidence:
`planned` is good because the Gateway returned a durable receipt, and `failed`
is bad because retry policy reached dead letter. Cancelled work is excluded.
Correlate a breach with provider error ratio, recovery queue age, and worker
capacity; raising batch size cannot repair a failing provider.

