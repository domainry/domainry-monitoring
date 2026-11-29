# IM synchronous delivery health

## Database pool capacity

IM sends a message by committing one synchronous database transaction. The
capacity card therefore shows the database driver's exact in-use connection
count and configured maximum. Sustained pressure can make sends wait before a
transaction even starts. Correlate pool utilization with message-persistence
latency and database traces; investigate slow or blocked queries before raising
the limit. A larger pool can overload the same database rather than create
capacity.

## SSE connections

The SSE card is the exact number of streams currently open in this IM process.
The code has no configured SSE admission ceiling, so Monitor deliberately shows
current usage without a fake limit or headroom. SSE is only a stateless sync
hint: clients recover messages from durable sequence cursors. Connection loss
does not imply message loss. If resource pressure requires a ceiling, add an
enforced admission limit in IM first and then publish that same limit through
the Provider.

## Synchronous message persistence

`message_persistence` covers the end-to-end application call from an accepted
send request through the committed repository transaction. Its five-minute
error ratio and mean latency include successful commits and server-side
internal, unavailable, rate-limited, or otherwise unclassified failures.
Malformed input, authorization rejection, missing resources, and conflicts are
client/domain outcomes and do not degrade the storage dependency. Inspect the
linked request/database trace and pool capacity; there is no background sender
to restart.

## Message delivery SLO

The 99% five-minute objective uses the same eligible synchronous message
attempts: a committed message is good and a server-side failure is bad. The
central alert requires at least 20 attempts so a single low-traffic failure is
not presented as sustained availability evidence. Compare the bad count with
message-persistence latency and traces, then repair the database or application
failure at the commit boundary.

## Ownership boundaries

IM has no server-side send queue, delivery worker, or external messaging
provider. It must not report a zero-depth queue or a fabricated provider quota;
the quota signal is explicitly `not_configured`. Identity owns login and
session health, while Knowledge owns attachment object storage and its quota.
Diagnose those concerns through their owner cards and alerts instead of
duplicating them under IM.
