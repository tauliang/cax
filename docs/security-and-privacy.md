# Security and data boundaries

This is a single-instance, private demonstration with up to four synthetic agencies.
Provider fixtures establish no real identity assurance. Unknown evidence stays
unknown; a successful sign-in never establishes benefit eligibility.

## Data inventory

| Surface | Permitted data | Retention and controls |
|---|---|---|
| Gateway RAM | verified issuer/subject, minimal assurance, opaque root handle, pending OIDC verifier | bounded10,000-entry stores; login5min; session15min idle/60min absolute; no snapshots |
| CAX RAM | opaque context, CSRF, session bundle/manual selections, per-service consent bindings and tombstones, data revisions, minimal statuses and opaque retry metadata | session15min idle/60min absolute; consent bounded by session; cache<=120sec; disconnect retires only its service generation; logout retires the session epoch |
| Agency database | its pairwise subject/account, requests, grants, local decision/audit | durable synthetic records; separate database/role per agency; explicit operator reset/migration |
| Agency RAM | replay JTIs, one-use launches, local sessions and parent session handles | assertion<=60sec; launch30sec; local session15min idle/60min absolute; current root/grant checked for every protected resource |
| Browser | opaque HttpOnly host-only cookies; transient React state | no localStorage/sessionStorage/IndexedDB/service worker; no-store private HTML/API; history may contain brief opaque OIDC/handoff codes, never identity assertions/tokens |
| Application logs | startup/configuration errors without input values | separate per-process streams; no request-body/query/access logging; local log files in protected ignored state directory |
| Traces/analytics | none enabled | browser test traces disabled; no stable citizen analytics/join key |
| Crash surfaces | process memory/environment may contain secrets | disable core dumps (`ulimit -c 0`), restrict process/host access; do not collect heap dumps against partner data |

Private values can remain in managed process memory until garbage collection;
deleting session records is not a claim of immediate physical RAM erasure. A
same-user local development host is not a hostile multi-tenant boundary. The
container setup mounts only each role's keys and injects only its own secrets.

## Threat and regression matrix

| Attack or failure | Enforcement and tests |
|---|---|
| Incorrect issuer/audience/azp/signature/nonce/time; JWKS rollover | `internal/idme/client_test.go`: real discovery/token/JWKS HTTP and signed RSA fixtures; approved algorithms/endpoints; no token-supplied key URLs |
| Wrong agency/caller/action/purpose, replay, ciphertext substitution | `internal/trust/*test.go`, `internal/agencyhttp/server_test.go`: ES256+JWE, exact audience/resource/nonce/time and mTLS thumbprint; agency-local replay store |
| Identity injection or unsupported fields/states | `api/*test.go`, strict64KiB JSON input and response schemas; public APIs exclude upstream/pairwise subjects and tokens |
| Cross-person request GET/cancel; duplicate/conflicting submissions | `internal/agency/store_test.go`, portal and HTTP tests; subject+operation scoped idempotency, row locks, atomic audit/transition transactions |
| Cached-active state followed by revocation | agency policy re-evaluated at every authorize/launch/resource; browser integration checks both portal launch and existing agency session rejection |
| Login/launch CSRF and browser mismatch | one-use5min flow binding, PKCE/state/nonce, CSRF for mutations; two-phase30sec launch binds CAX session/service/generation and destination cookie hash |
| Late response after disconnect/logout/config expiry | portal generation/lifetime checks before and after upstream response; no stale cache repopulation |
| Malformed/expired/untrusted metadata or endpoint injection | signed externally pinned metadata; exact allowlists, distinct public cookie hostnames, per-role TLS identities, startup and running expiry guard |
| Agency outage/policy failure | bounded2sec call/3sec composition, max4 concurrent calls, per-agency circuit; unavailable/indeterminate instead of eligibility denial |
| Rotation and subject continuity | provider JWKS rollover tests; independently generated signing/decryption/TLS material; agency `MigrateSubject` retires old alias and preserves existing records without granting new access |

The independent review identified logout handle loss, introspection extending
parent idle lifetime, shared-cookie-host metadata, launcher secret over-sharing,
terminal-request recovery, and rendered status expiry. Each has a regression
test or scoped launcher check; the final verification report records their
resolution. A real staging certificate/key rollover drill is separate from
these local tests and remains a release acceptance task.

## Logout, expiry, and restart

CAX sign-out is local application logout. It does not promise ID.me-wide
sign-out or revoke agency grants. A failed gateway revocation leaves a closing
session that can retry sign-out, with consent/cache/private operations disabled.
Agency introspection does not renew the gateway's parent idle deadline.

On CAX startup, an authenticated single-instance reset invalidates previous
gateway contexts and pending flows. The same instance ID is idempotent across
lost-response retries. Public exploration remains available while initialization
is retrying; readiness and sign-in are blocked until it succeeds. Restarting an
agency clears its browser sessions but preserves its durable requests/grants.

A network partition prevents an atomic cross-process revocation guarantee.
Unreachable introspection fails closed; a CAX-to-gateway-only partition can
delay revocation until the gateway's existing idle/absolute deadline. This MVP
has no shared-signal bus or durable revocation queue. Document this boundary in
any demo and do not describe the system as production ready.

## Privacy verification

Public contract tests reject canary identity fields; signed-response tests reject
unexpected fields. Two-browser integration checks request ownership, different
agency behavior, logout, and empty web storage. CAX has no database configuration
or persistent workflow model. Launchers use per-process environment allowlists;
the secret scanner excludes only ignored local/dependency/build state.

These checks cover declared application surfaces. A partner-data heap/log/ingress
canary inspection and a deployed telemetry review require the real private
environment. Those remain unchecked in the acceptance ledger.

The [November 8 local Login.gov privacy sweep](evidence/enrichment/E7.2-logingov-local-privacy.md)
adds a signed-token regression and a fixture browser scan of CAX responses,
storage, restored page content, logs and aggregate delivery metrics.
