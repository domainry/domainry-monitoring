# Plane delivery and bootstrap

## Ownership boundary

Plane owns immutable Application Delivery publication, first-development
foundation builds, project initialization, and the public HTTP admission
boundary. Runtime and business modules own product execution after the source
package is installed. Do not copy Runtime/module queues or capacity into the
Plane owner.

The dependency-train command is synchronous release tooling. Plane Server has
no dependency-train worker or durable job table, so Monitor evaluates release
integrity instead of inventing a queue.

## HTTP and bootstrap capacity

`plane.http_concurrency` is the exact number of public requests currently
admitted against `PLANE_HTTP_MAX_IN_FLIGHT`. `plane.bootstrap_concurrency` is
the exact number of foundation builds and project initializations running
against `PLANE_BOOTSTRAP_MAX_IN_FLIGHT`. Both limits are enforced by the same
code that publishes current/limit; exhaustion rejects new work with HTTP 503.

1. Check whether HTTP capacity alone is exhausted or the narrower bootstrap
   pool is also full.
2. Open the slow request traces and distinguish artifact download, Verdent
   Passport validation, and source-package rendering.
3. Repair the slow dependency or operation before increasing a limit. Raising
   bootstrap concurrency increases CPU and memory pressure from parallel ZIP
   rendering.
4. Confirm current drops below limit and 503 responses stop.

Do not run a second Plane instance on another local port as a capacity fix.

## Application Delivery integrity

`plane.application_delivery` validates the published manifest and hashes the
Runtime client SDK, frontend product, and builder Skill on every observation.
`plane.delivery_artifacts.current` is the exact sum of the three verified
logical artifact sizes. Plane currently owns no artifact quota, so limit and
headroom remain absent rather than being synthesized from filesystem size.

On failure, rebuild and atomically publish the complete Application Delivery
release. Never replace only one archive under an existing manifest and never
edit the manifest checksum or size to match an unreviewed file.

## Dependency train integrity

`plane.dependency_train` compares every published Domainry module for which the
running binary exposes build information. A different version is drift. No
comparable released version evidence is unknown, not healthy.

1. Compare the binary tag, Application Delivery control-plane version, and
   manifest Go-module catalog.
2. Run the normal dependency-train release workflow once; do not patch a
   generated manifest or add a local `replace` directive.
3. Rebuild Plane and all Application Delivery artifacts from the same commit.
4. Verify the dependency state becomes available before publishing clients.

## Verdent Passport

Plane records only real token-validation calls. Invalid or expired user tokens
prove that Passport responded and therefore do not count as dependency
failures. Transport errors, throttling, server errors, and invalid upstream
responses count as unavailable. An idle five-minute window is explicitly
unknown and does not page; `not_configured`, degraded, and unavailable do.

Check the configured Passport origin, TLS/network path, upstream status and
linked validation trace. Do not log, paste into alert labels, or copy the
presented bearer token into incident notes.

## Bootstrap success SLO

`plane.bootstrap_success` is a five-minute 99% objective over accepted
foundation builds and project initializations. Invalid request JSON and invalid
project input are client errors and are excluded. A counted failure is a real
server-side render, delivery, or initialization failure.

Inspect the failed trace, Application Delivery integrity, and process resource
pressure. After repair, submit one valid initialization through the normal
authenticated route and verify the SLO window recovers; do not bypass signing
or Verdent authentication to manufacture a successful sample.
