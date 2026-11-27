# Agency event delivery and recovery

E12.2 implements a bounded display-cache optimization. These custom
`request-changed` and `grant-changed` messages are not CAEP session events. There
is no incoming Login.gov event feed or claim of Login.gov-wide/global logout.
Only local CAX consent/logout and agency-owned authorization/revocation apply.
Real Login.gov MFA and different-account acceptance remain open.

The signed `lifecycle_events_v1` capability enables the agency runtime hook. It
uses agency mTLS credentials, an ES256 signature, and only the signed CAX private
origin plus `/internal/v1/events`. Redirects are refused. The receiver requires
the matching agency certificate role, pinned key, strict schema, scope, validity,
and <=64 KiB envelope. Event content cannot supply a status or authorize an
operation. Every protected action still obtains a current agency decision.

Migration 006 preserves schema-5 accounts, aliases, requests, grants, audit,
subscriptions, stream counters, payloads and original expiries. It adds durable
attempt counts, retry deadlines and lease tokens/expiries. Schema upgrades are
transactional and rerunnable; future schema versions are refused. Do not edit
private existing deployment metadata or use setup to overwrite keys.

The agency's dedicated PostgreSQL connection owns an advisory leadership lock
and LISTEN subscription. Standby processes block on that database lock, with
cancellation, instead of polling for leadership. One scheduler admits at most four leased attempts,
including leases left by a previous process. Claim, acknowledgment and retry
transactions take the same capacity-first advisory lock as business writes and
finish before signing/network work. Each HTTP attempt is capped at two seconds
and the remaining original event validity. Attempts are never extended by restart.
A failed attempt waits base 1, 2, 4, 8, 16, then 30 seconds, multiplied by uniform
0.8–1.2 jitter: at the cap the actual delay is 24–36 seconds. Crash leases retain
a persisted recovery deadline. An old token cannot acknowledge a replacement
lease. Lost LISTEN cancels and joins attempts; the runtime restarts its hook.

Committed outbox/subscription inserts send an empty PostgreSQL notification,
including direct-SQL and lazily materialized producers; rollbacks are silent.
There is no timer that scans an empty queue periodically. The scheduler sleeps
until notification, completion, retry/lease expiry, subscription/event expiry,
dead-letter retention, or deployment expiry. Database failures use the existing
bounded runtime startup retry. No background agency-status polling is introduced.

Pending records remain bounded at 10,000 per agency, including leased records.
Capacity admission failure aborts the complete business/audit/outbox transaction.
Expired payloads are removed and replaced with minimal agency dead-letter
records: random event ID, fixed outcome, attempt count and retention timestamps.
No handle, account, session, consent or event body remains in these diagnostics.
Retention ends at event expiry +24 hours (or sooner); at most 10,000 diagnostics
are kept. Admission and delivery cleanup enforce expiry after downtime.

CAX uses an event mutex followed by one atomic passive session-store mutation.
Session callbacks never acquire the event mutex. Routing scans at most 10,000
sessions with at most four subscriptions each; it adds no secondary identity
index. This bounded linear scan trades CPU for simple retirement/lock ordering;
T15 must measure contention at its intended synthetic workload. Events never
record citizen activity or extend the 15-minute idle or 60-minute absolute limit.

Receipt keys include agency, service and event ID. Fingerprints cover canonical
verified payloads, not randomized ECDSA signatures. At most 10,000 receipts are
live, each bounded by event/subscription/consent/session idle/session absolute/
metadata validity. A full live receipt table returns 503 without applying or
remembering the event. A reused event ID with a changed live payload is rejected.
The ID receipt, per-subscription/type stream version and affected data revision
are committed under the same locks before 204. Duplicates and older stream
versions are acknowledged as safe discards. Unknown or retired routes are safely
discarded. An unresolved verification marker is preserved and cannot expose
private state. No event changes consent, epoch, selections, canonical operation
keys/versions or pending/resolved/rejected attempt metadata.

A real invalidation deletes only the matching service's display cache and bumps
its data revision. Existing `sameData` and coalescing guards prevent an old HTTP
reply from repopulating it. Request and grant streams are separate and monotonic
across new request rows. An ordinary next interaction fetches authoritative
status with fresh consent/assertion checks. If delivery is lost or partitioned,
the cache remains bounded by 120 seconds and every shorter supporting validity;
protected actions always reauthorize. Failed registration is safe and uses this
same bounded foreground fallback. Withdrawal/logout retire active routing before
remote cleanup. Old queued events cannot revive retired/restarted sessions.

`GET /internal/v1/delivery-metrics` is on the private agency mTLS listener and
requires the CAX role. It returns only process-total attempts, delivered, failed,
total attempt latency seconds and the oldest pending age at the last scheduler
snapshot. No variable labels, identifiers, payloads or cross-agency join keys are
exposed. An empty queue reports age zero. Metrics reset on process restart;
agency outbox retry state does not.

For an owned local synthetic walkthrough, provision fresh private state with
`devsetup --local-fixture --provider synthetic --synthetic-profile
synthetic-validated-v1 --lifecycle-events` and a distinct base port. Run
`web/playwright.delivery.config.ts` with the generated local/database environment,
`CAX_TEST_PROVIDER=synthetic`, and the local reviewer URL. Traces, screenshots and
video are disabled. The test warms ordinary cacheable status, approves and revokes
through the reviewer UI, waits for delivery, checks ordinary cacheable status,
and separately clicks **Refresh statuses**. Only an explicitly intended populated
rerun uses `CAX_DELIVERY_REUSE_OPEN=1` for a retained open request; it does not reset
agency state. Run `web/playwright.events.config.ts` in a separate fresh group.

On shutdown the runtime cancels and joins delivery before closing the agency
pool. A restart resumes pending retry/lease deadlines without a new producer.
Do not manually ACK or delete a pending row to make a dashboard look current.
Restore the trusted callback/network, inspect only aggregate private metrics,
and let retry or original expiry resolve it. At queue saturation, callers receive
retryable unavailability; restore delivery or await bounded expiry before retrying
the original logical operation. Never substitute a new operation key for an
unknown outcome. Actual-provider checks use wall clocks and human MFA; the local
synthetic clock/fixture controls are not enabled for staging or real profiles.

The T11 verification groups have been stopped and their five owned private
directories, including generated keys, removed after ownership, process, database
and port checks. See [cleanup evidence](evidence/enrichment/E12.2/cleanup.json).
Reproduce the walkthrough with fresh owned state; the recorded populated-restart
evidence describes the completed run, whose private state is no longer retained.
