# CAX trust and API contracts

`api/public.yaml` is the citizen API source. Go types are generated with the pinned `go tool oapi-codegen`; TypeScript types are generated with the pinned `npm --prefix web run generate`. Every object rejects unknown fields, and the Go boundary validator limits JSON payloads to 64 KiB. Schema errors do not echo data.

Service states describe a relationship: active, pending, action_required, suspended, expired, unconnected, unavailable. Authorization effects describe an operation: allow, deny, assurance_required, action_required, indeterminate. An outage yields unavailable/indeterminate. It is never relabeled as an eligibility denial.

Internal transport types are in `internal/federation`. Portal code receives ciphertext in an envelope, a session-scoped opaque context handle, and a minimal assurance summary. Identity claims, raw provider tokens, subjects, account mappings, grant records, and reviewer evidence never enter public schemas.

The internal gateway assertion service consumes an authenticated caller, context handle, agency/service/action/purpose, request nonce, and signed scoped consent manifest. The gateway supplies the subject and verified assurance itself. The signed identity payload is encrypted to the agency and bound to the internal caller's certificate.

Agency operations are status, authorize, create/read/cancel request, launch intent, launch completion, and local logout. Each operation requires the appropriate action-bound assertion. Responses are signed and bound to CAX, service, nonce, issuance, and expiration; their data must satisfy the public display schema. An opaque reference cannot confer access.

Request idempotency is scoped to agency subject, service, operation, and key. Repeating the same payload returns the existing request; conflicting reuse fails. Approval/cancellation uses a transaction/row lock so one transition commits and the loser receives the actual state.

Login and launch completion codes are random, single use, and bound to the relevant browser transaction. Login has a 5-minute transaction deadline. Launch codes have a 30-second maximum lifetime. Identity assertions and access tokens remain on server channels.

Session limits are 15 minutes idle and 60 minutes absolute. Assertions live for at most 60 seconds and no longer than supporting context. Status cache lives for at most 120 seconds and no longer than agency validity, session, or consent. Withdrawal changes the session generation, so late responses cannot repopulate state.

Configuration is signed, versioned, expiry-bounded, and allowlisted. Provider-specific assurance claims remain unknown until the real sandbox profile supplies approved evidence. Test fixtures cannot become staging configuration.

## Custom agency lifecycle invalidations (E12.1)

`api/events.yaml` generates the strict `LifecycleInvalidation` and `Subscription`
models. `request-changed` and `grant-changed` are custom CAX invalidations, not
standard CAEP events. No Login.gov incoming event feed, global SSO logout, or
SSF/CAEP conformance is implemented. Login.gov remains authentication only.

Signed v5 metadata negotiates `lifecycle_events_v1` after the existing capabilities
and requires `cax_internal_url`, an independently validated HTTPS origin. Setup
`--lifecycle-events` enables this for ordinary ID.me-compatible or Login.gov
profiles with simulated agencies; the explicit synthetic profile enables it by
default. Existing v1–v4 and existing five-capability v5 deployments stay compatible.
New setup refuses overwriting private state. Delivery is fixed to the trusted
metadata origin plus `/internal/v1/events`; subscribe accepts no callback URL.

After explicit service consent, CAX preallocates a random handle per service in
its bounded server session (10,000 sessions, at most four configured services per
session). `POST /federation/v2/subscriptions` requires the CAX mTLS role, an opaque
gateway-signed/agency-encrypted assertion, nonce, action `subscribe`, service ID,
and `subscription:{handle,generation,expires_at}`. Ownership comes exclusively
from the private assertion; caller-supplied subjects are rejected. A private
`subscription_lease` inside that assertion carries the consent ID/generation and
trusted expiry: the minimum of gateway context absolute expiry, current consent,
signed metadata expiry, and the current 15-minute idle cap. The assertion remains
a <=60-second credential. The agency also introspects the agency session before
registration and rejects a requested expiry beyond the private lease. Identical
registrations are idempotent; changing a handle's owner/session/consent/generation
or expiry conflicts. No event renews this lease or touches citizen idle time.

`POST /federation/v2/subscriptions/unsubscribe` accepts the subscription object
under the CAX mTLS role. The handle is a delivery address, never a login credential.
Retirement creates a bounded-lifetime tombstone even when registration has not
arrived, preventing late registration from restoring a withdrawn generation.
CAX invalidates local consent/epoch before remote retirement, prioritizes gateway
authority retirement, and does not let failed agency cleanup keep an acknowledged
withdrawal pending. Unknown gateway outcomes remain pending. Withdrawal retires
only that service; logout, context replacement, expiry, and failed/unknown
registration retire the captured routing. Network failure cannot restore local
authority; the agency's independently enforced lease expiry bounds the residual
mapping. Registration failures leave authoritative foreground status available;
there is no business replay or background browser polling.

Migration 004 preserves populated accounts, aliases, requests, grants, audit and
idempotency. Request/grant row triggers append minimal outbox JSON in the same
transaction as business state and agency audit. Separate account/service/type
stream counters remain monotonic across new requests (whose row versions reset).
Grant stream versions are not `approval_version`. The event contains only ID,
schema version, issuer/audience, service/type, security-clock occurrence/expiry,
stream version, opaque subscription handle and consent generation. Each fanout
has a unique `(handle,type,aggregate_version)`; retries emit no duplicate logical
transition. An unchanged grant after request denial emits no grant event.
Scheduled activation, review due, and expiry are materialized lazily exactly once
with audit and outbox; an injected business clock never controls event validity.

Agency transactions acquire the database-local capacity advisory lock first,
then reviewer idempotency admission, then account and request/grant locks. SQL
statement triggers also take capacity before row writes, including direct
request/grant/account/subscription/outbox SQL writes. Arbitrary operator SQL that
manually locks rows before acquiring admission is not a supported writer path.
The single-agency serialization deliberately favors simple atomic admission in
this demo; T15 must measure its contention. A successful transaction cannot exceed
10,000 pending rows; required fanout that cannot fit aborts the complete business,
audit and outbox transaction with retryable unavailable (HTTP 503). A database
constraint/statement guard also protects direct outbox writes. Expired pending
rows are excluded from delivery and reclaimed on admission/`CleanupEvents`;
dead rows require `retain_until <= dead_at+24h`. `CleanupEvents` is scoped to the
owning agency and uses security time. No process can deliver expired rows even
before physical cleanup after downtime. Events expire at the earlier of five
minutes and subscription expiry, and payload/transport limits are <=64 KiB.

The private CAX receiver authenticates the actual agency mTLS role, verifies its
pinned ES256 key and protected document type `cax-lifecycle+jws`, then checks the
strict required-field schema, audience, issuer/service, validity and byte limit.
Identity/profile/evidence/grant fields are rejected. E12.2 returns 204 only after
atomic invalidation or a verified safe duplicate/stale discard. Receipt saturation
returns retryable 503 without marking the event processed. Per-type monotonic
versions are scoped to the active subscription generation, independent of request
row versions. Migration 006 adds persistent delivery leases and retry deadlines,
commit-aware wakeups, and minimal <=24-hour agency dead letters; CAX keeps only
bounded transient receipts and stream state. See the [delivery and recovery
contract](event-delivery.md) for worker, jitter, expiry, privacy, no-idle-touch,
metrics, fallback and runtime shutdown details. Reading `PendingEvents` still
does not acknowledge or delete events.

T10 review corrections: subscription acknowledgments and receipt comparisons use
handle/generation plus `ExpiresAt.Equal`, so equivalent UTC instants survive JSON
round trips even when Go location objects differ. The initial withdrawal CAS moves
the handle out of active `Subscriptions` into a separate per-service
`RetiredSubscriptions` cleanup receipt before any remote call. Receipts are bounded
by the configured services and parent session, never used as event routing, and
retained on unknown gateway outcomes. A stale cleanup targets only its captured
old handle; matching epoch/binding/receipt checks cannot delete a reconnected route.

Migration 005 pins `agency_metadata.agency_id` from explicitly configured trusted
`Store.Options.AgencyID`, rejects a later explicit different identity, and permits
an omitted identity to reuse an existing pin. Legacy databases without an explicit
identity retain NULL until a later trusted bind; the compatibility reviewer/policy
fallback to service ID is not an event issuer. Legacy non-event operations continue,
but subscription admission and required fanout fail closed while identity is
unbound. Direct SQL event writers read only the persisted pin, ignoring any
`cax.agency_id` setting. Existing queued payloads and expiries are not rewritten:
a malformed pre-upgrade issuer remains invalid and expires under its original
five-minute bound. Populated schema-4 upgrades and reruns preserve existing data.
