# Deployment and recovery

## Private staging prerequisites

`deploy/compose.staging.yaml` is a deployment template, not an already deployed
environment. Provision private DNS/ingress, participant access restrictions,
egress allowlists, TLS1.3 service certificates with the expected SPIFFE role,
independent role keys and agency PostgreSQL databases/roles, and approved ID.me
sandbox client credentials. Use `https://api.idmelabs.com/oidc` and a registered
gateway callback. Production issuers and fixtures are rejected in staging.

The local `devsetup` tool deliberately cannot mint staging configuration. An
operator-controlled signer must issue a version1.0.0 `deployment.Manifest`
(`internal/deployment/deployment.go`) as `cax-config+jws`, with only public keys.
Distribute its public signing JWK through an independent pinned channel. Give
each public role a different hostname: cookies are not scoped by port.

Mount `/run/cax/<role>` and `/run/cax/public` read-only for each service; mount
only the gateway's derivation roots at the gateway. The operator may receive a
separate minimal derivation-only directory for migration/enrollment. Role key
directories must be accessible to the runtime UID and not group/world writable;
private key files require0600. Keep config-signing and CA private keys offline.
Never mount the full host key tree into CAX or an agency.

Gateway secrets: `IDME_CLIENT_ID`, `IDME_CLIENT_SECRET`, `IDME_SCOPE`. Agency A:
`CAX_AGENCY_A_DSN`, `CAX_OPERATOR_TOKEN_A`; B uses the corresponding B variables.
CAX gets none of these. All roles receive only signed-config/key paths and
`CAX_MODE=staging`. Use secret-manager injection rather than command arguments.
Agency database transport must verify the server (`sslmode=verify-full`) in
staging; local synthetic loops use `sslmode=disable` only on loopback.

The private Compose network is intentionally isolated and publishes no ports.
Before using it, supply private ingress and narrowly controlled gateway-to-ID.me
and agency-to-database connectivity. The template cannot reach external ID.me
as shipped. Disable ingress query/body logging, redact OIDC/handoff URLs, disable
core dumps, and configure a scheduled platform shutdown after the demo window.
No hosting, DNS, participant access, or scheduled shutdown was created here.

## Build and release

```sh
docker build -f deploy/Dockerfile --build-arg SERVICE=cax -t cax:candidate .
docker build -f deploy/Dockerfile --build-arg SERVICE=gateway -t cax:gateway .
docker build -f deploy/Dockerfile --build-arg SERVICE=mock-agency -t cax:agency .
```

The build pins base images by digest, uses the Go module graph/npm lockfile, and
creates static binaries with a non-root distroless runtime. Push immutable image
digests to your private registry only after CI and real-sandbox acceptance. Images
contain no local keys or records. Runtime root filesystems are read-only, all
capabilities dropped, and process memory limits total1GiB in the template.

Record the prior image/config digests before release. Validate signed metadata
offline, back up each synthetic agency database independently, then start one
gateway, one CAX, and two agency instances. `/healthz` tests liveness; `/readyz`
must pass before private sign-in. Exercise the real callback plus each agency's
current authorization before admitting demo participants. Never bypass issuer,
nonce, signature, endpoint, or assurance checks to make a provider profile work.

## Rollback and key migration

Stop admission, stop the candidate processes, restore prior image/config digests
with still-valid trust material, and rerun readiness/authorization smoke tests.
Memory sessions are deliberately lost and participants sign in again. A CAX
startup reset invalidates prior gateway roots. Do not restore process snapshots.

Agency schema upgrades use numbered transactions protected by an advisory lock.
There is no destructive down migration. Legacy active or suspended grants with
no expiry are capped once at their existing `updated_at` plus 24 hours; existing
non-null expiries and terminal states remain unchanged. An older unversioned
writer is not safe against the scheduled-grant schema. Stop admission and use
only a binary whose schema and mutation semantics have been verified compatible;
when compatibility is unknown, restore a backup into a separate database and
verify it before switching that agency's credentials and configuration. Never
drop a shared database as a rollback shortcut.

For signing/encryption/TLS rotation, provision independent keys/certificates,
publish matching signed metadata and pinned CA/signing material, restart the
single-instance services, and require fresh login. This MVP has no overlapping
multi-key rollover window; availability during rotation is not guaranteed.
This local agency/TLS rotation is separate from the registered Login.gov client
certificate overlap and retirement exercise, which remains an actual-provider
gate until independently recorded. Derivation-key rotation additionally requires an agency-controlled old-to-new
pairwise-subject migration via `democtl migrate` **before** using the new root.
Do not simply replace an HMAC key: it would produce new subjects. Migration
preserves the account/requests/grants and retires the old alias; merging accounts
is rejected. Keep migration input out of CAX and ordinary telemetry.

## Failure exercises

Stop one agency: the other status should still succeed while the stopped one is
unavailable/indeterminate. Restore it and refresh after its15sec circuit window.
Revoke a grant with an active tile cached: the next launch and existing resource
must fail. Interrupt gateway access during sign-out: private operations stop and
the same session can retry sign-out. Restart CAX: readiness blocks sign-in until
the authenticated gateway reset completes. An expired config requires a new
trusted signed file and restart, never a disabled expiry check.

The full private staging deployment/rollback, real-provider capability profile,
and independent human handoff are pending external acceptance evidence.
