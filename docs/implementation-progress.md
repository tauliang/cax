# CAX MVP implementation progress

Plan: CAX ID.me sandbox MVP, approved October 31, 2026. Authority: GitHub roadmap #1 and story issues #10-#37.

## Execution record

- Baseline: remote `feat/mvp` and `main` both at `6da17c18d9f77d52c39d59ea31ec570c9f582e0d`; repository contains LICENSE only and no existing tests.
- Isolation: a dedicated task checkout at `/private/tmp/cax-mvp-20261031`; user explicitly authorized committing and pushing `feat/mvp`.
- External readiness: IDME_CLIENT_ID, IDME_CLIENT_SECRET, IDME_ISSUER, and IDME_SCOPE are absent. Real-provider acceptance remains pending; local provider fixtures support independent implementation.
- Runtime: Go 1.26.3, Node 25.6.1, npm 11.9.0; native PostgreSQL tools are installed. Docker Desktop is installed but its daemon is stopped.

## Interface review

- Gateway -> CAX: opaque context only; public contract cannot expose upstream or agency subjects.
- Gateway -> agency: encrypted signed assertion; caller/agency/action/consent binding is validated before use.
- CAX -> agency: authenticated, correlated status/request/launch operations; no durable CAX workflow record.
- Agency -> UI: service state and authorization effect remain distinct; all protected operations recheck current policy.
- Ruling: external ID.me readiness gates live acceptance, while implementation proceeds against explicit test fixtures. Cost if wrong: unsupported provider behavior may require adapter changes; no live readiness is asserted.
- Ruling: use a dedicated clean checkout on the user-selected branch instead of changing the Jobs workspace. Cost if wrong: none to existing user edits; the remote remains the durable handoff.

## Story evidence

Every story remains open until its full acceptance criteria have evidence. Partial implementation and external prerequisites are recorded without checking unverified boxes.

- E1.1 / #10: configuration safety implemented with a documented capability matrix. RED: unsafe staging configurations were accepted by the initial stub. GREEN: `go test -race -cover ./...`, config 100.0%. Real-provider round trip, partner profile, accounts, assurance, and encryption observations remain pending.
- E1.2 / #11: canonical public/private OpenAPI contracts and generated Go/TypeScript types implemented. RED: missing status contract and permissive boundary validation. GREEN: API tests cover identity injection, unknown state, required fields, malformed/oversized/trailing JSON, and caller-supplied subject rejection; API package 85.7%. TypeScript typecheck and generation pass.
- Toolchain compatibility: pin TypeScript 5.9.3 because the current OpenAPI generator declares a TypeScript 5 peer. Keep generator 7.13.0 with patched minimatch 11; generation/typecheck pass and npm audit reports zero vulnerabilities. An older generator was evaluated and rejected because its dependency chain had advisories.
- E2.4 / #16 foundation: bounded in-memory TTL store implemented. RED: missing session values, unbounded duplicate replacement, and lost atomic updates. GREEN: `go test -race -cover ./internal/transient`, 95.0%; tests cover idle/absolute expiry, capacity reclamation, one successful consume among 30 concurrent callers, atomic update, and no expired-state resurrection. Session HTTP/logout integration remains to be implemented.

## Integrated implementation evidence

- E2.2/E2.3: real HTTP/RSA OIDC fixtures exercise issuer/audience/nonce/time validation and JWKS rollover; identity assertions use ES256 inside RSA-OAEP-256/A256GCM, separate derivation roots, exact scope/caller binding, and replay protection. Package coverage: idme90.0%, trust90.1%.
- E4.1-E4.4: isolated native PostgreSQL tests cover independent database roles, owned durable requests, payload-bound idempotency, approval/cancellation races, current OPA decisions, audit rollback, revocation, and explicit subject migration. Agency domain88.5%, HTTP/mTLS integration90.9%.
- E8 foundation: protected key provisioning, TLS1.3 peer role validation, strict JSON, signed expiring metadata, and separate public cookie host validation. Transport85.6%, deployment86.0%.
- Toolchain gate: initial Go1.26.3 scan found reachable standard-library advisories. Updated minimum/compiler/container to Go1.26.10; fresh govulncheck reports zero reachable vulnerabilities. Generated and command source remain included in the aggregate Go coverage denominator.
- Independent review caught failed-logout handle loss, introspection extending parent idle lifetime, shared-cookie-host metadata, local environment over-sharing, terminal-request UI recovery, and stale rendered status. Regression fixes are in progress and remain a release gate.

## Final local outcome

- All28 stories have implementation/test evidence; the per-criterion ledger records180/201 verified. Real ID.me profile/credentials, human screen-reader/deployed canary checks, controlled private staging/rotation/rollback/shutdown, independent human handoff and hosted CI remain open gates.
- Independent review regressions are resolved, including the later retired-instance reset retry and original-Unicode hostname alias cases. Final targeted review PASS; no remaining important finding.
- Final whole-source race suite passes, with all generated/command statements included in coverage. Frontend43 tests pass all four85% gates. Native fullstack2/2, container fullstack2/2, final isolated rediscovery journey2/2, desktop/mobile fixture4/4 pass.
- Actual signed local setup, separate TLS roles/cookie domains, current-policy launches, request/cancel/reapply/rediscovery, and operator-only inspection were exercised. Role environment inspection shows no agency DB/operator/provider secret in CAX.
- Two10-minute20rps/200-session workloads completed24,000 requests, no errors. Maximum sampled application RSS113.75MiB; cache-enabled p95<=9.26ms, uncached p95<=11.10ms. Reports distinguish startup/config hardening from measured routing builds, database/client overhead, and excluded external provider/device activity.
- GitHub hosted workflow did not start any steps: account payments failed or spending limit needs adjustment. No billing setting was changed. Local checks and final pinned container builds passed; hosted CI is not reported green.
- User explicitly chose pushing `feat/mvp`; retain the checkout and branch, with no merge to main or new PR. Local synthetic services are stopped after verification, while ignored private state remains available for a fresh authorized demo.
