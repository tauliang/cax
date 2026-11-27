# Login.gov Private Key JWT Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add Login.gov sandbox basic sign-in using OIDC Authorization Code and `private_key_jwt`, preserving CAX's identity/authorization boundaries and existing ID.me behavior.

**Architecture:** Add a gateway-only Login.gov adapter selected by signed deployment configuration. Reuse gateway state/nonce, browser binding, completion redemption, sessions, agency-specific subject derivation, and local logout. Each deployment enables exactly one provider; there is no account linking or browser-controlled provider switching.

**Tech Stack:** Existing Go 1.26.10+, coreos/go-oidc, go-jose, React/TypeScript, PostgreSQL/OPA, Vitest and Playwright. No new identity service or database.

**Spec:** The user requested a Login.gov sandbox integration with OIDC JWT and confirmed basic sign-in first. This document contains the proposed design and implementation plan for review; implementation is now locally verified; see `docs/logingov-acceptance.md` and `docs/verification.md` for completion and remaining live gates.

## Global Constraints

- Preserve `internal/idme` behavior and existing ID.me manifests, routes, tests, and local demo. Shared plumbing changes require compatibility tests.
- Login.gov sandbox only: issuer `https://idp.int.identitysandbox.gov`; production Login.gov is rejected in this increment.
- Use `private_key_jwt` for client authentication. Client assertion JWTs authenticate CAX; returned ID-token JWTs authenticate users. They are distinct and use distinct key ownership.
- Initial scope is `openid`; request `urn:acr.login.gov:auth-only` and `prompt=select_account`. Confirm that this exact configuration is enabled for the registered sandbox application.
- Do not request email, name, date of birth, SSN, identity proofing, or offline access. Do not add UserInfo initially; missing authentication freshness remains unknown.
- No automatic IAL2, AAL2, or FAL promotion from login, requested ACR, or sandbox activity. Preserve provenance and a versioned mapping; unsupported evidence stays unknown.
- Private keys, tokens, provider subjects, and raw claims stay inside the gateway. CAX/React receive only the existing opaque session/completion representation.
- Keep 5-minute login transactions, 15-minute idle/60-minute absolute sessions, <=60-second internal assertions, 30-second handoffs, mTLS, consent, and agency authorization unchanged.
- Retain the 64 KiB upstream response bound, bounded timeouts, issuer/JWKS endpoint pinning and sanitized errors for the new adapter.
- Go aggregate statement coverage >=85%, including commands/generated source. Frontend statements, branches, functions and lines each >=85%.
- No merge, deployment, remote sandbox configuration change, or live login is implied by approval of the plan. Interactive MFA remains human-operated.

## Review Focus

1. A callback from the inactive provider cannot establish a session or consume a valid transaction.
2. A changed provider must not relabel an existing ID.me subject/grant as Login.gov or merge people by email.
3. A mismatched, expired, weak, unreadable or unsafe signing key fails startup without exposing its contents.
4. Malformed claims, token substitution, key rollover and network failure fail safely without stronger assurance or retained tokens.
5. Basic sign-in may succeed while an agency correctly refuses access for insufficient assurance; the UI must distinguish those outcomes.

## Proposed design and file boundaries

Recommended approach: add a provider adapter and a small shared identity type, rather than modifying ID.me into a combined adapter. This preserves the existing implementation and lets tests exercise each protocol independently. Replacing ID.me outright would break the request to leave it alone; implementing login in React would move keys/tokens outside the existing gateway boundary.

Create:
- `internal/identity/identity.go`: provider-neutral identity result.
- `internal/logingov/config.go`, `client.go`, `assertion.go`, `keys.go` and matching `_test.go` files: Login.gov configuration, protocol, JWT signing and key loading.
- `internal/logingov/fixture_test.go`: local HTTP OIDC server exercising the production adapter with test-only keys.
- `docs/logingov-sandbox.md`: registration, secret injection, walkthrough, recovery, rotation and evidence.
- `web/e2e/logingov.spec.ts`: opt-in real-stack sandbox walkthrough or synthetic provider-specific test; no automated real MFA.

Modify:
- `internal/gateway/gateway.go`, `auth.go`, `assertions.go` and tests: neutral identity, active-provider callback and CSP-bound assertions.
- `internal/config/config.go`, `internal/deployment/deployment.go`, `setup.go`, `cmd/devsetup/main.go`, `cmd/gateway/main.go` and tests: compatible provider selection and a new signed manifest version.
- `internal/trust/assertions.go`, `internal/agencyhttp/server.go`, `cmd/democtl/main.go` and tests: accept only the deployment's configured CSP and keep local fixture enrollment separate from real sandbox identities.
- `internal/portal/server.go`, `web/src/App.tsx`, relevant frontend tests and generated API files if the public provider label is exposed there: show the selected sign-in provider without exposing identity data.
- `scripts/dev.sh`, `scripts/compose-local.sh`, Compose gateway mounts/environment and related launcher tests: mount provider keys only into the gateway.
- `README.md`, `docs/acceptance.md`, `docs/verification.md`, `.github/workflows/verify.yml`: setup and evidence, provider-specific checks, existing gates.

## Task 1: Preserve existing behavior while separating provider identity

**Interfaces:** Create `identity.Identity { Issuer string; Subject string; Assurance federation.Assurance }`. Change `idme.Identity` to a type alias of `identity.Identity` so existing consumers remain source compatible. Gateway `Client.AuthURL(state, nonce, verifier string) string` remains unchanged; `Client.Complete(context.Context, string, string, string) (identity.Identity, error)` becomes provider neutral. Add validated gateway `CSPID` and callback path options; omitted values retain the legacy ID.me defaults.

- [ ] Add `TestLegacyIDMEProviderDefaultsRemainCompatible`, `TestInactiveProviderCallbackRejected`, and `TestProviderBoundSubjectDerivation` before implementation. Assert existing ID.me subject bytes remain unchanged and changing CSP yields a different derived subject.
- [ ] Run `go test ./internal/gateway ./internal/trust ./internal/idme`; confirm new cases fail for the missing selection behavior.
- [ ] Implement the neutral identity/alias and selected callback (`/auth/logingov/callback` for Login.gov, existing ID.me callback preserved). Derive subjects and populate assertion CSP from the trusted deployment choice, never browser input.
- [ ] Extend assertion validation and agency runtime configuration together: an agency explicitly pins its expected CSP; merely allowing two strings is insufficient. Test mismatched CSP rejection with otherwise valid signatures.
- [ ] Run existing gateway/trust/agency/API tests under `-race`, then commit the compatibility refactor.

## Task 2: Configure the sandbox and load gateway-only credentials

**Interfaces:** Create `logingov.Config { Issuer, ClientID, RedirectURI, PrivateKeyPath string; Scopes, ACRValues []string }`, `logingov.Validate(Config) error`, and `logingov.LoadSigningKey(path string) (*rsa.PrivateKey, error)`.

- [ ] Add failing tests for sandbox issuer pinning, production/arbitrary issuer rejection, exact callback validation, empty client ID, scope/ACR policy, missing key, symlink/public-permission key, unsupported PEM, non-RSA and RSA <2048 bits.
- [ ] Add signed manifest v2 with an upstream provider ID, issuer and callback/configuration policy. Keep v1 decoding/validation and ID.me defaults intact; reject conflicting legacy/new fields. Do not put private key bytes in the manifest.
- [ ] Implement separate Login.gov validation instead of weakening ID.me's required-secret checks. Load `LOGIN_GOV_CLIENT_ID` and `LOGIN_GOV_PRIVATE_KEY_FILE` in the gateway; pin issuer/callback through signed configuration. Strictly allow approved scope/ACR values.
- [ ] Add setup options to produce Login.gov configuration without overwriting ID.me files. Mount the Login.gov key read-only into the gateway only; do not reuse internal signing, agency encryption, derivation or TLS keys.
- [ ] Run configuration/deployment/command/launcher tests, prove existing v1 manifests still work, then commit.

## Task 3: Implement signed client assertions and token validation

**Interfaces:** `logingov.New(ctx context.Context, cfg Config, key *rsa.PrivateKey) (*Client, error)` implements the gateway `Client` interface. Internal `newClientAssertion(clientID, tokenURL string, key *rsa.PrivateKey, now time.Time) (string, error)` signs a new assertion for every token request.

- [ ] Add failing tests that inspect the real HTTP token request and independently verify its signature: RS256; `iss=sub=client_id`; exact discovered/pinned token URL in `aud`; unpredictable unique `jti`; `exp=now+60s`; correct assertion type; authorization code; no shared client secret. Use a test clock for assertions.
- [ ] Implement authorization URLs with `response_type=code`, configured callback, `openid`, `prompt=select_account`, approved auth-only ACR, and gateway-generated state/nonce. State/nonce remain >=22 characters. Do not assume combined PKCE support: use the documented private-key JWT flow, retaining the verifier interface for compatibility.
- [ ] Implement server-side token exchange with form-encoded `client_assertion` and `client_assertion_type=urn:ietf:params:oauth:client-assertion-type:jwt-bearer`. Add only parameters supported by the confirmed sandbox profile; do not inherit ID.me's `client_secret_post` behavior.
- [ ] Validate returned ID tokens with discovered JWKS and RS256, exact issuer, audience/authorized party, signature, nonce, exp/iat/nbf and bounded clock skew. Validate `at_hash` and `c_hash` when supplied. Reject empty/oversized subject and malformed required claims.
- [ ] Reuse the response-size/timeout guarantees without changing ID.me behavior. Pin discovery/token/JWKS destinations; never follow token-supplied `jku`/`x5u`. Test chunked oversized responses, redirects, unknown keys and rollover.
- [ ] Return only normalized identity and conservative assurance with `logingov:` provenance. Discard access/ID tokens after validation. Do not fetch UserInfo or synthesize `auth_time`; absent freshness remains unknown.
- [ ] Run `go test -race ./internal/logingov ./internal/gateway`; commit after wrong-signature/issuer/audience/nonce, replay, expired assertion, malformed JWT, timeout and token-hash mismatch cases pass.

## Task 4: Wire Login.gov into CAX and its synthetic agency journey

**Interfaces:** `cmd/gateway.Build` chooses exactly one configured adapter. Public provider metadata contains only ID/display label; no subject, scope-derived assurance, key path or tokens. Continue using the existing session/completion contract.

- [ ] Add failing runtime tests for Login.gov selection, inactive callback rejection and ID.me compatibility. Add React tests for the Login.gov button and safe unavailable/cancel/expired outcomes.
- [ ] Wire the adapter, callback, provider label and active CSP through signed configuration and gateway/agency startup. Preserve user consent, encrypted assertions and destination-browser handoffs.
- [ ] Update simulation text to name the active provider. Present insufficient assurance as an agency decision; auth-only login must not silently downgrade agency policies to make the demo pass.
- [ ] Build an explicitly local, test-only Login.gov-profile fixture using registered test public keys. Test successful login, cancellation, reused assertion/code, changed callback, two-person ownership, repeated-login stability, cross-agency subject separation and session expiry.
- [ ] Keep fixture issuers forbidden in staging. `democtl --person` stays local-only; real sandbox fixture enrollment uses an explicit agency-owned verified pairwise subject, never an email or guessed provider ID. Use fresh synthetic databases so old ID.me grants cannot appear linked.
- [ ] Run gateway/agency API tests, frontend tests and full-stack Playwright journeys; commit.

## Task 5: Reproducible verification and real sandbox acceptance

- [ ] Run `make generate`, confirm no unexplained generated drift, then `make coverage build audit`. Retain >=85% coverage thresholds; do not exclude new executable code to meet them.
- [ ] Run desktop/mobile keyboard/axe tests and fresh native full-stack tests with the synthetic private-key JWT provider. Verify no tokens/claims in public responses, URLs beyond the transient authorization callback, logs or browser storage.
- [ ] Exercise signing-certificate rollover with overlapping registered public certificates; test retired/unregistered key rejection and safe rollback. Record provider-key rollover separately from client-certificate rotation.
- [ ] Document the real sandbox configuration and walkthrough. Before the live run, obtain the nonsecret client ID, exact registered callback, public-certificate fingerprint and enabled authentication profile. Load the private key from a protected file/secret mount; never paste it into chat or commit it.
- [ ] With the user operating MFA, complete real login, cancel/retry, logout/relogin and two-person isolation where accounts are available. Verify provider/agency separation and no accidental grant; capture only sanitized metadata and pass/fail results.
- [ ] Record local and actual Login.gov evidence separately. Keep production, identity-proofing, global provider logout and human accessibility acceptance out of completed scope unless independently performed.
- [ ] Update README/acceptance/verification and create a focused PR from `codex/logingov-oidc` targeting `feat/mvp`. Do not push implementation onto the shared MVP branch until integration is requested. Hosted CI remains an external gate if billing restrictions persist.

## Sandbox details needed before the live walkthrough

1. Login.gov client ID and exact registered redirect URI (nonsecret).
2. Whether the matching RSA public certificate is already registered; its fingerprint is sufficient for planning.
3. The private-key file/secret-manager location, supplied through secure configuration rather than chat.
4. Confirmation of `openid` and auth-only configuration, and one authorized sandbox account; a second account is needed to validate real two-person isolation.

Local implementation and fixture testing can proceed before those inputs are available. They do not prove the live sandbox works.

## Acceptance for this increment

- [ ] Existing ID.me tests and local demo remain compatible.
- [ ] Real Login.gov sandbox basic sign-in succeeds with a signed client assertion and independently validated ID token.
- [ ] Failed/cancelled/replayed/mismatched transactions cannot establish a session.
- [ ] Gateway retains identity; CAX sees only opaque session/routing context; agencies own grants and access decisions.
- [ ] Provider subjects stay segregated, and no automatic cross-provider account linking occurs.
- [ ] Unit/API/browser tests pass with >=85% coverage and explicit live-vs-fixture evidence.

## Official references checked October 31, 2026

- [Getting started / private-key JWT](https://developers.login.gov/oidc/getting-started/)
- [Authorization parameters and assurance choices](https://developers.login.gov/oidc/authorization/)
- [Token exchange, client assertion and ID-token claims](https://developers.login.gov/oidc/token/)
- [UserInfo and optional authentication freshness](https://developers.login.gov/oidc/user-info/)

The 60-second client-assertion lifetime is a proposed CAX choice within Login.gov's recommendation for short-lived assertions. Minimum key strength is RSA 2048; RSA 3072 is the proposed generation default. Actual app registration values must be verified before the live walkthrough.

## Execution notes

The user subsequently requested one Login.gov commit directly on `feat/mvp` for
PR #38, superseding the separate-branch/PR suggestion. Public certificate
configuration was added during review so real-mode startup can reject expired
or mismatched keys before discovery. The repeatable mock uses its independently
generated public-key-only registration; no real provider call occurred. Planning
checkboxes above describe the original work breakdown; the acceptance ledger is
the canonical completion record.
