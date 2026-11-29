# Delivery lifecycle capacity and release health

## Attachment scope capacity

Delivery enforces two exact per-scope limits in the write path: 10 active
attachments for one Feature and 100 active PNG attachments for one acceptance
review. The capacity cards show the highest active count across all scopes, not
global object-store bytes. `current / limit` therefore answers whether any one
scope is about to reject an upload. Find the affected scope through the
authenticated Delivery product UI, remove obsolete evidence only after its
retention need is checked, and do not raise the limit to compensate for broken
cleanup. Object-store volume capacity belongs to its storage owner and is not
invented here.

## Feature delivery backlog

`feature_backlog` counts Features in the durable `confirmed` state. Arrival is
the five-minute rate of Features entering the ordered delivery list; completion
is the five-minute rate of Features that started delivery. Oldest age comes from
the real `queued_at` timestamp. Delivery has no background Feature worker: Deck
roles start delivery explicitly. A static backlog is therefore displayed but
does not mean a worker is broken. `growing` means new confirmations have
outpaced starts for 30 minutes. Review team ownership and delivery sequencing;
do not restart the service or invent worker concurrency.

## Release reconciliation

`release_reconciliation` contains Releases whose latest deployment receipt had
the durable `unknown` outcome. Oldest age starts at that exact deployment
attempt, not at Release creation. Obtain authoritative platform evidence using
the receipt and environment references in the authenticated Delivery view,
then submit the existing reconciliation command as success or failure. Never
retry blindly: doing so can deploy twice while the first outcome is unknown.

## Release artifact integrity

Every persisted Release must retain a non-empty version, code revision,
Product revision reference, environment reference, positive Product revision,
and a valid 32-byte SHA-256 model digest. A degraded dependency means durable
Release identity is incomplete, not that an external artifact server timed
out. Stop further deployment for the affected Release, inspect the command and
trace that wrote it, and repair the source invariant before recreating the
Release. Monitor metrics intentionally omit Release, Product, Workspace, hash,
and environment identifiers.

## Deployment completion SLO

The five-minute 99% objective is computed from normalized durable deployment
attempts. `success` and the requested `unpublished` outcome are good;
`failure`, `cancelled`, and resolved `unknown` outcomes are bad. An unresolved
unknown attempt is excluded from the ratio and appears in the reconciliation
queue instead. Correlate a breach with Release reconciliation, artifact
integrity, and the bounded Tempo trace link. Do not treat a low-traffic single
failure as sustained SLO evidence; the central alert requires at least five
resolved attempts.
