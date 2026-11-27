# Deployment and recovery

## Private staging prerequisites

`deploy/compose.staging.yaml` is a deployment template, not an already deployed
environment. Provision private DNS/ingress, participant access restrictions,
egress allowlists, TLS 1.3 service certificates with the expected SPIFFE role,
independent role keys and agency PostgreSQL databases/roles. Select the provider
with signed metadata and the matching Compose configuration. Production issuers
and fixtures are rejected in staging.

The local `devsetup` tool deliberately cannot mint staging configuration. An
operator-controlled signer must issue a `deployment.Manifest`
(`internal/deployment/deployment.go`) as `cax-config+jws`, with only public keys.
For the five-bundle enrichment release, use version `5.0.0` with its matching
reviewer origins and negotiated capabilities.
Distribute its public signing JWK through an independent pinned channel. Give
each public role a different hostname: cookies are not scoped by port.

Mount `/run/cax/<role>` and `/run/cax/public` read-only for each service; mount
only the gateway's derivation roots at the gateway. The operator may receive a
separate minimal derivation-only directory for migration/enrollment. Role key
directories must be accessible to the runtime UID and not group/world writable;
private key files require0600. Keep config-signing and CA private keys offline.
Never mount the full host key tree into CAX or an agency.

The base template supports the existing ID.me sandbox configuration through
`gateway.env` (`IDME_CLIENT_ID`, `IDME_CLIENT_SECRET`, `IDME_SCOPE`).
Each agency has its own `CAX_AGENCY_<A|B|C|D>_DSN` and
`CAX_OPERATOR_TOKEN_<A|B|C|D>`. CAX gets none of these. Supply agency-managed
reviewer and agency-admin credentials where the signed configuration enables
reviewers; staging rejects the local seeded accounts. Use secret-manager
injection rather than command arguments.
Agency database transport must verify the server (`sslmode=verify-full`) in
staging; local synthetic loops use `sslmode=disable` only on loopback.

The private Compose network is intentionally isolated and publishes no ports.
Before using it, supply private ingress, narrowly controlled gateway-to-provider
connectivity and agency-to-database connectivity. Keep internal service listeners
off ingress and preserve role-checked mTLS between services. Disable ingress
query/body logging, redact OIDC and handoff URLs, disable core dumps, and
schedule shutdown after the demo window.

### Login.gov sandbox profile

Use a dedicated sandbox client registered for OIDC Private Key JWT. The signed
manifest must select `logingov` and bind `upstream` to
`https://idp.int.identitysandbox.gov/`, the registered client ID and public
certificate, `openid`, and `urn:acr.login.gov:auth-only`. Register the exact
`https://<gateway-host>/auth/logingov/callback`. Restrict participant access
and route the callback to the gateway on the signed HTTPS origin. Use distinct
HTTPS hostnames for the portal, gateway, agencies and reviewer consoles.
Allow only approved sandbox endpoint DNS and HTTPS egress from the gateway.
Each service binds the host and port in its signed URLs. Map those listener
hostnames to the owning container on the private network and use distinct ports
for listeners that share a container IP. Route browser-facing origins through
the authorized ingress; do not route the CAX, gateway or agency internal
listeners through it.

Use Compose v2.24.4 or later. The [Login.gov override](../deploy/compose.staging.logingov.yaml)
removes the ID.me environment file and mounts only the Login.gov private key
into the gateway. Provision the matching RSA PEM at
`${CAX_SECRETS_DIR}/login.gov/private.pem` with mode 0600 and ownership readable
by UID 65532. Keep the registered public certificate in signed metadata; keep
the private key out of the manifest, images, evidence and logs.

```sh
docker compose -f deploy/compose.staging.yaml \
  -f deploy/compose.staging.logingov.yaml --profile college \
  config --no-env-resolution --quiet
```

Use the same files and profile for the approved release. The `college` profile
starts agencies C and D alongside A and B, as required for all five bundles.
Validate signed metadata against the separately pinned signer and confirm that
all three image variables use approved digests. Keep a redacted record of
readiness, the browser sign-in and agency walkthrough, log and telemetry
canaries, shutdown and rollback. Rehearse restoration of each synthetic agency
database into a separate instance before switching credentials or admission.
The template and local checks do not establish a deployed staging result.

For PR #60, Compose 2.39.2 rendered all six application roles with placeholder
digests and empty agency env files. The render confirmed an internal network,
no published ports, read-only mounts, and a gateway-only Login.gov key with
no ID.me env file. Signed-manifest tests cover v5 Login.gov staging acceptance
and rejection of fixture/production issuers, mismatched callbacks, missing
certificates and shared reviewer origins.

## Build and release

```sh
docker build -f deploy/Dockerfile --build-arg SERVICE=cax -t cax:candidate .
docker build -f deploy/Dockerfile --build-arg SERVICE=gateway -t cax:gateway .
docker build -f deploy/Dockerfile --build-arg SERVICE=mock-agency -t cax:agency .
```

The build pins base images by digest, uses the Go module graph/npm lockfile, and
creates static binaries with a non-root distroless runtime. Push immutable image
digests to your private registry only after CI and real-sandbox acceptance. Images
contain no local keys or records. Runtime root filesystems are read-only and
all capabilities are dropped. The template sets a 256 MiB limit per service;
the measured aggregate application RSS budget is tracked separately.

Record the prior image/config digests before release. Validate signed metadata
offline, back up each synthetic agency database independently, then start one
gateway, one CAX, and the agencies named in the signed manifest. `/healthz` tests liveness; `/readyz`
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

The [local trust rotation exercise](evidence/enrichment/E7.1-internal-trust-rotation.md) records verified cutover and agency alias continuity. For signing/encryption/TLS rotation, provision independent keys/certificates,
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
