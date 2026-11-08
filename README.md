# Citizen Access Exchange

[![Branch verification](https://github.com/tauliang/cax/actions/workflows/verify.yml/badge.svg?branch=feat%2Fenrichment)](https://github.com/tauliang/cax/actions?query=branch%3Afeat%2Fenrichment)

CAX is a private MVP of federated service discovery and agency-owned authorization.
Go runs the gateway, portal backend, and four agency simulators. React/TypeScript
provides the browser interface. The real-provider adapter accepts ID.me sandbox;
the repeatable local demo uses an explicitly synthetic OIDC provider.
Login.gov sandbox basic sign-in is also supported through a separate
`private_key_jwt` adapter; ID.me remains compatible.

The gateway handles identity. CAX holds opaque session context and explicit
service consent. Agencies own accounts, OPA policy, requests, grants, and audit.
An active dashboard tile never authorizes a protected operation by itself.
Recommended bundles select services for review; they confer no eligibility or
agency access. All agencies are clearly labeled simulations.

## Demo service bundles

Fresh deployments include five editable bundles: Retirement, College Student, Veteran, Parent/Caregiver and Job Transition. They reuse four synthetic services; selecting recommendations grants no access or eligibility. See the [catalog matrix and fresh-state guide](docs/demo-v2-catalog.md). Existing signed deployments retain their catalog and private state.

## Login.gov sandbox integration

Use `CAX_PROVIDER=logingov` with a **fresh** native or Compose state directory to
run the local Login.gov-profile mock. It verifies signed client JWTs and makes
no real provider calls. The gateway alone receives the client private key.

```sh
CAX_PROVIDER=logingov CAX_LOCAL_DIR="$PWD/var-logingov" \
CAX_LOCAL_BASE_PORT=18080 CAX_PG_PORT=55433 bash scripts/dev.sh
```

Populate [the configuration sample](config/logingov-sandbox.env.example) with
your sandbox values; the [Login.gov runbook](docs/logingov-sandbox.md#fill-in-the-configuration-sample)
shows how to generate signed configuration and start the app.

The [Login.gov runbook](docs/logingov-sandbox.md) documents required configurable
parameters: client ID, sandbox issuer, exact callback URI, RSA private-key file,
matching public certificate, scope and ACR values. Configure/sign these with `bin/devsetup` flags or the
supported environment defaults. Real sandbox mode requires your registered
certificate/key pair and uses human-operated MFA. Basic sign-in is `openid` /
`urn:acr.login.gov:auth-only`; it does not prove identity or grant agency access.

[Login.gov acceptance](docs/logingov-acceptance.md) maps all 28 existing stories
to the explicit Login.gov criteria now included in every story and retains
remaining live gates.
Real sandbox sign-in with MFA, cancellation, repeat sign-in with one account,
and the simulated approval, launch and revocation journey passed. Second-account
isolation and private deployment are deferred. The [current acceptance ledger](docs/enrichment-acceptance.md)
lists the remaining sandbox and independent review gates. ID.me live work remains on hold.

## Start the local demo

Install Go 1.26.10+, Node 24+, Python 3, curl, and Docker with Compose. From a fresh
checkout:

```sh
git switch feat/enrichment
npm --prefix web ci
npm --prefix agency-web ci
bash scripts/compose-local.sh up
```

Open **http://cax.localhost:18080** and use the synthetic Person A/B buttons.
This makes no real ID.me requests. The launcher generates independent local
keys and database credentials in an ignored 0700 directory; each application
gets only its own secrets. Public ports bind host loopback. Internal TLS and
PostgreSQL ports stay unpublished.

```sh
bash scripts/compose-local.sh operator --agency agency-b enroll --person person-a --state active
bash scripts/compose-local.sh operator --agency agency-a inspect --person person-a
bash scripts/compose-local.sh down
```

See [container setup, custom ports, reset and operator access](docs/local-containers.md).
`destroy` explicitly removes only that project's managed synthetic state/volume.
Local metadata expires within 24 hours; generate fresh state after expiry.

For native development, install PostgreSQL tools (`initdb`, `pg_ctl`, `psql`) on
PATH, then run:

```sh
CAX_LOCAL_DIR="$PWD/var-native" CAX_LOCAL_BASE_PORT=18080 bash scripts/dev.sh
```

Choose a free port range and run one launcher at a time. Native PostgreSQL defaults
to 55432 (`CAX_PG_PORT` overrides it). Ctrl-C stops only the launcher's own children
and database; synthetic agency records remain in its private directory.

## Walk through the authorization flow

1. As operator, enroll Person A in the health demo using the command above.
2. As citizen, sign in as Person A. Nothing is connected or preselected.
3. Select retirement/health, review the status-query purpose/duration, and allow
   the selected checks. Health is active; retirement requires an access request.
4. Confirm a retirement request. Obtain its opaque ID and current version from the agency reviewer queue, then
   run `operator --agency agency-a review --request-id REQUEST_ID --decision approve --expected-version VERSION --idempotency-key STABLE_RETRY_KEY --operator demo-reviewer`.
5. Refresh statuses and confirm launch. The agency checks the current grant and
   a short-lived handoff bound to the destination browser.
6. Read `operator --agency agency-a inspect --person person-a` for the current `grant.version`.
   Run `operator --agency agency-a grant --person person-a --state revoked --expected-version GRANT_VERSION --idempotency-key STABLE_GRANT_RETRY_KEY --operator demo-reviewer`
   while the active tile is still displayed. The next launch and existing agency
   resource fail.
7. Sign out of CAX; the other agency session also loses its parent context.
   Durable grants remain. Sign in as Person B in another browser to verify
   independent records.

Prefix abbreviated operator commands above with `bash scripts/compose-local.sh`.
`review --decision deny` denies a pending request; `grant --state suspended`
suspends access; `grant --state active` resumes a suspended grant. Initial access
comes from explicit fixture enrollment or approval. Repeated enrollment/approval
cannot restore a revoked grant. `migrate --old-subject ... --new-subject ...`
performs an approved agency-owned pairwise-subject change.

Inspection returns private operator JSON, at most 100 requests/audit entries,
explicit truncation flags, and a 64 KiB bound. Identity subjects/assertion claims
are excluded. Keep captured output private. `--person` is local-fixture-only;
staging uses a verified agency-specific subject.

## Verification and coverage

```sh
make generate
make coverage build audit
cd web
npx playwright install chromium
npm run test:e2e
```

The Go gate measures **all repository Go statements**, including command and
generated source, and requires **>=85%**. Frontend statements, branches,
functions, and lines each require **>=85%**. Tests include real PostgreSQL
isolation/transactions, cryptographic assertions, HTTP/OIDC, TLS/mTLS, API
boundaries, React flows, and browser accessibility checks. `audit` runs module
verification, vet, npm audit, govulncheck, and a redacted secret scan. CI checks
formatting and generated contract drift too.

For full browser tests against native services, source that launcher's environment
and run from the repository root:

```sh
set -a
source var-native/local.env
set +a
CAX_FULLSTACK=1 web/node_modules/.bin/playwright test --config web/playwright.fullstack.config.ts
```

`PLAYWRIGHT_CHANNEL=chrome` uses installed Google Chrome. For containers, set
`CAX_DEMOCTL` to the generated private operator wrapper; see the container guide.
Use fresh synthetic databases for each full acceptance run. Browser traces are
disabled to avoid retaining sign-in/session artifacts.

Actual native and container full-stack suites passed. Local fixtures never count
as real ID.me evidence. See [verification](docs/verification.md) and
[footprint measurements](docs/footprint-baseline.md) for results and limitations.

## Acceptance checklist

Each story's exact acceptance checklist is versioned under [docs/stories](docs/stories).
[Acceptance status](docs/acceptance.md) maps all 28 stories to implementation/tests.
Checked boxes mean verified evidence; missing external checks remain open.

The [PR #38 follow-up audit](docs/pr38-audit.md) reviews every story against its
GitHub acceptance criteria and names the remaining actions and responsible roles.
Its OIDC boundary fix rejects discovery, token, and JWKS responses over 64 KiB
before decoding, including streamed responses. The [historical MVP ledger](docs/acceptance.md)
records **218/245 verified criteria** for its 28-story scope. The earlier audit recorded 180/201 before
Login.gov requirements were added; synthetic providers never satisfy live gates.

- [x] Separate gateway/CAX/four agency Go runtimes and static TypeScript frontend.
- [x] Strict OpenAPI contracts and generated Go/TypeScript types.
- [x] PKCE/OIDC validation, unknown assurance handling, agency-specific subjects,
  encrypted scoped assertions, caller binding and replay rejection.
- [x] Signed expiring metadata, separate cookie hosts, consent, withdrawal, and
  two independent editable recommendation bundles.
- [x] College Student Demo with independent FAFSA/IRS simulators and full synthetic consent/request/cancel/approval/launch/revocation flows.
- [x] Agency-owned OPA policy, durable owned requests, idempotency, atomic
  review/cancellation, operator inspection and subject migration.
- [x] Bounded/coalesced status routing, fresh protected checks, browser-bound
  launch, current revocation and coordinated local logout.
- [x] Desktop/mobile browser checks and real local/container journeys.
- [x] Enforced >=85% backend/frontend coverage and source security checks.
- [x] Configurable Login.gov private-key JWT basic sign-in, certificate/key
  matching and a human-assisted real sandbox login/consent/request/cancel/logout journey.
- [ ] Real Login.gov repeat-login/second-account/full protected-action and
  client-certificate retirement checks, plus the provider-profile workload.
- [ ] Real ID.me application/profile, authorized accounts and live walkthrough (on hold).
- [ ] Human screen-reader walkthrough and deployed canary/ingress inspection.
- [ ] Private staging deployment, key/certificate rollover/rollback, scheduled
  shutdown and independent human handoff.
- [x] Complete hosted and standard Compose verification. Both hosted workflows and the standard Compose scenario passed on the corrected revision `879eb87`. [Verification record](docs/evidence/enrichment/E13.3.md)

All 28 story files and their GitHub issues now include Login.gov-specific
acceptance criteria. The historical MVP ledger records **218/245 verified criteria**; open
ID.me gates and unperformed real/deployed checks remain visible.

The remaining items are release acceptance gates. Stories/epics with unchecked
criteria stay open. The [GitHub roadmap](https://github.com/tauliang/cax/issues/1)
retains their cross-dependencies.

## Operating boundaries

Sessions use bounded process-local memory: login 5 min, idle 15 min, absolute
60 min; assertions <=60 sec, handoffs 30 sec, cache <=120 sec and never beyond
consent/context validity. Calls are bounded at 4 concurrent, 2 sec per agency /
3 sec composition; refresh is limited per session. There is no background poll.
Precompressed assets avoid per-request compression work.

Restart requires fresh login. A new CAX process initializes the gateway through
an authenticated idempotent reset before sign-in becomes ready; public discovery
remains available during retries. Failed sign-out disables private operations
while retaining its revocation retry handle. Network partitions impose bounded
revocation limits described in [security/privacy](docs/security-and-privacy.md).

Real sandbox mode requires partner-approved scope/callback/client configuration,
TLS identities, signed metadata and separately injected secrets. Staging rejects
production identity providers and fixtures. See the
[private Login.gov staging profile](docs/deployment.md#logingov-sandbox-profile),
[provider readiness](docs/idme-sandbox-profile.md),
[deployment/rollback](docs/deployment.md), and [architecture](docs/implementation-plan.md).

This MVP has no live federal agency integration, eligibility determination,
delegation, notifications, shared-signal bus, high availability or production
compliance assertion. Resource measurements are proxies, not carbon estimates.

### Agency reviewer demo

Fresh local setup signs distinct reviewer origins into the v3 deployment manifest. For the default base port, agency A is at `http://review-agency-a.localhost:18100` (B–D use base + 21–23). The separate `agency-web` build is served only by each agency's reviewer listener. Existing v1/v2 manifests continue to load without a reviewer listener. `scripts/dev.sh` builds both frontends; Compose builds and publishes the reviewer ports as well.

Each fresh setup writes independent local reviewer and administrator credentials to `keys/agency-a/reviewer.json` and `keys/agency-a/reviewer-admin.json` (and the corresponding B–D directories), mode 0600. The administrator can create additional viewer, reviewer, or administrator identities through the CSRF-protected agency API; existing identities are never overwritten. Read the file privately to sign in; do not put it in source control, CAX, or shared logs. The identity is inserted only if absent, so restarting cannot replace an existing reviewer or agency record. For staging, provide an agency-controlled credential file with `source` set to `agency`; startup rejects `seeded-local`, and authentication also rejects previously seeded identities. Agency administrators should manage that file and database outside CAX. The reviewer session is host-only, HttpOnly, CSRF-protected, idle-limited to 15 minutes and absolutely limited to 60 minutes. Each agency permits up to 10,000 concurrent live reviewer sessions; expired sessions are removed on login and admission fails closed at capacity. Every private reviewer request carries the session’s `X-CSRF-Token` binding; a mismatch returns 401 without clearing another tab’s cookie. Session bootstrap is the only exempt read, and mutations also require the configured origin. The private operator CLI remains separate.

The API boundary is documented in `api/reviewer.yaml`. Request summaries contain an agency-local account reference, status, creation time, and permitted actions; they contain no upstream subject, provider token or identity claim. The [human-assisted Login.gov sandbox run](docs/evidence/enrichment/E13.2/pr60-real-signed-in.md) verified that the actual signed-in citizen's simulated request appeared only in the owning agency queue.


## Enrichment story delivery

All 15 stories have local implementation on `feat/enrichment`, one commit per story; external acceptance gates remain open. The [E9–E13 plan](docs/superpowers/plans/2026-10-31-demo-v2-e9-e13.md), [169-criterion source matrix](docs/superpowers/plans/2026-10-31-demo-v2-requirements.csv), and [acceptance/evidence ledger](docs/enrichment-acceptance.md) distinguish automated implementation from actual-provider/manual/private-release acceptance. A checked implementation item below does not close pending live criteria.

- [x] **E9.1** — isolated agency reviewer origin, credentials, viewer/reviewer/admin roles, scoped queues, current decisions, transactional audit, session/CSRF/logout and compatible native/Compose provisioning. [Live reviewer denials](docs/evidence/enrichment/E9.1-logingov-reviewer-denial.md) and [scoped payload privacy](docs/evidence/enrichment/E9.1-logingov-reviewer-privacy.md) passed.
- [x] **E9.2** — additional-information workflow and versioned concurrent decisions. [Evidence](docs/evidence/enrichment/E9.2.md); real sign-in, synthetic approval/launch, denial and information/cancellation passed. Second-account isolation remains open.
- [x] **E9.3** — scheduled grants and access reviews. The live grant and expiry checks passed, and the story owner accepted the paired clock evidence. [Scheduled grant](docs/evidence/enrichment/E9.3-logingov-scheduled-grant.md) · [Clock comparison](docs/evidence/enrichment/E9.3-logingov-clock-separation.md)
- [x] **E10.1** — five signed life-event bundles with reviewed synthetic metadata, anonymous discovery and native/Compose legacy-state preservation. [Evidence](docs/evidence/enrichment/E10.1.md); real signed-out discovery and catalog privacy passed, and authenticated assurance checks remain open.
- [x] **E10.2** — per-service consent, gateway retirement, response-loss-safe request retries and overlap-safe session bundle review. [Evidence and recovery runbook](docs/evidence/enrichment/E10.2.md); real consent for all five bundles passed with agency counts. Account-switch checks remain open.
- [ ] **E10.3** — [registered Login.gov return and recovery focus](docs/evidence/enrichment/E10.3-logingov-recovery.md) passed. The independent screen-reader and second-account gates remain open.
- [x] **E11.1** — versioned provider capabilities and action-specific assurance, private evidence, freshness-bounded decisions and generated contracts. [Evidence](docs/evidence/enrichment/E11.1.md); [registered Login.gov claim types observed](docs/evidence/enrichment/E11.1-logingov-claim-presence.md). The [live agency policy exercise](docs/evidence/enrichment/E11.1-logingov-policy-outcomes.md) verified basic access and both assurance denials.
- [x] **E11.2** — bounded, negotiated verification continuations with same-account gateway replacement, recoverable results, fresh agency decisions and separate reconfirmation. [Evidence](docs/evidence/enrichment/E11.2.md); actual Login.gov human/second-account gates remain open.
- [x] **E11.3** — clearly synthetic stronger-assurance scenarios, explicit local profile, bound step-up and fresh agency decisions. [Evidence](docs/evidence/enrichment/E11.3.md) and [scenario instructions](docs/synthetic-assurance.md); the [live auth-only cases](docs/evidence/enrichment/E11.3-live-status.md) verified upgrade rejection and basic versus stronger access.
- [x] **E12.1** — agency subscriptions and transactional outbox. Live Login.gov verified [subscription scoping](docs/evidence/enrichment/E12.1-logingov-subscription-scope.md), [retirement](docs/evidence/enrichment/E12.1-logingov-subscription-retirement.md) and [outbox privacy](docs/evidence/enrichment/E12.1-logingov-event-privacy.md).
- [x] **E12.2** — bounded persistent event delivery and atomic consent-bound cache invalidation. [Evidence](docs/evidence/enrichment/E12.2.md) and [delivery runbook](docs/event-delivery.md); the real sandbox run verified approval and revocation on the next CAX interaction. Different-account and delayed-delivery isolation remain open.
- [x] **E12.3** — local delivery recovery and [registered Login.gov agency outage, recovery and revocation](docs/evidence/enrichment/E12.3-logingov-agency-outage.md) passed. Second-account isolation after late delivery remains open.
- [x] **E13.1** — executable adapter conformance kit, seven independently keyed profiles and separate reference executable. The human auth-only journey and repeat sign-in verified agency account continuity. [Adapter evidence](docs/evidence/enrichment/E13.1.md) · [Sandbox evidence](docs/evidence/enrichment/E13.2/pr60-real-signed-in.md)
- [x] **E13.2** — six signed, authenticated local scenarios, private build assets and scoped reset. [Runbook](docs/demo-v2-scenarios.md), [evidence](docs/evidence/enrichment/E13.2.md); human Login.gov gates remain open.
- [ ] **E13.3** — [integrated local verification and mapping](docs/evidence/enrichment/E13.3.md) delivered; independent handoff and other external gates remain open. Current final-review fix evidence and synthetic workload are recorded at the top of that report.

E9.1 verification: Go87.41% aggregate statement coverage; citizen frontend93.43/91.10/95.83/98.71%; reviewer frontend92.23/86.76/100/100%. Native and container synthetic reviewer journeys passed. ID.me live work remains on hold. The [acceptance ledger](docs/enrichment-acceptance.md) tracks the remaining provider, accessibility, hosted, staging and independent handoff checks.

Action-specific assurance and the currently supported provider capabilities are documented in [the provider capability matrix](docs/provider-capabilities.md). Stronger verification remains unavailable for the registered auth-only profile; public requirements are sanitized policy categories and do not disclose upstream claims.

### Timed grants and access reviews (E9.3)

Approvals and initial active synthetic enrollments use the agency demo policy: activation now, exclusive expiry after 24 hours, review due after 12 hours. This is a demo access policy, not federal entitlement adjudication. An authorized approval can instead provide `--starts-at`, `--expires-at` and optional `--review-due-at` to `democtl review`, using explicit UTC `Z` instants at microsecond precision. Activation must precede expiry; review must fall within that interval. For example, supply separately chosen future UTC wall-clock instants for a short demonstration. Reusing an approval retry key returns its original result without resetting the grant.

The agency reviewer origin has **Load grants and reviews**, with suspend, resume, revoke and due-review keep actions. Keep and resume preserve every deadline. `democtl grant --decision keep|suspend|resume|revoke` uses the same engine as the reviewer; each operation requires the current `grant.version` from `inspect` and a stable 16–128 character `--idempotency-key`. `--state suspended|active|revoked` remains a spelling for suspend/resume/revoke with those same preconditions. Legacy unversioned calls fail closed. Expiry is authoritative time evaluation, not an operator-set state. `--operator` never selects the server-authenticated operator-service identity or bypasses its agency-owned self-review mapping.

An expired or revoked grant cannot resume. Refresh the citizen status and, after reloading a tab, use **Retry same request** if shown to recover the retained original request result. This does not renew access. Then confirm an explicit **Request access** transaction with a new logical operation, and obtain a new agency approval. A pending legacy request cannot approve over an active or suspended grant. Denying a legacy request preserves any existing grant and its deadlines; grant changes require the versioned grant-decision path. Cached tiles and already-open agency resource sessions recheck the agency at the next protected operation.

Migration 003 caps formerly unbounded active/suspended legacy grants once at the original `updated_at + 24 hours`; old rows may immediately expire. It preserves every existing non-NULL expiry exactly. When `updated_at` is at or after a fixed expiry, only the new migration activation is normalized to one microsecond before that expiry. Terminal, denied and unconnected states remain unchanged. Upgrading/restarting never renews a deadline. Due review items are persisted per approval version, including after restart, and authorization needs no scheduler or browser polling.

Only signed v4 metadata advertising `timed_grants_v1` and v2 federation exposes the sanitized current display deadline and next action. V1 replies retain their existing shape. Test-only `BusinessNow` requires an explicit synthetic label and is separate from security time; signed local scenario controls can advance fixture business time; actual-provider clock controls are rejected. Actual Login.gov demonstrations use short wall-clock schedules, the one authorized account, and human-operated MFA. Live provider criteria remain open in the [E9.3 evidence and criterion map](docs/evidence/enrichment/E9.3.md).

E12.1 subscription profiles use signed v5 `lifecycle_events_v1` metadata and the
fixed private CAX mTLS event origin. New local setup can opt in with
`--lifecycle-events`; the explicit synthetic profile enables it automatically.
Existing deployment keys/configuration are never overwritten. The receiver
verifies events and atomically invalidates only the affected active service cache;
bounded delivery retries persist only in agency databases. See [the subscription contract](docs/contracts.md#custom-agency-lifecycle-invalidations-e121)
and [scoped evidence](docs/evidence/enrichment/E12.1.md). Actual Login.gov retirement
passed in the [human-operated withdrawal, logout and idle-expiry run](docs/evidence/enrichment/E12.1-logingov-subscription-retirement.md).

Integrated fixture and hosted verification, and the remaining human and private gates, are described
in [verification](docs/verification.md) and the
[enrichment acceptance map](docs/enrichment-acceptance.md). The native journey
runner provisions separate private state for mutation-bearing cases; the
performance runner targets only loopback synthetic services.
[Local trust rotation](docs/evidence/enrichment/E7.1-internal-trust-rotation.md) covers the provider signing fixture, internal keys and agency account continuity. Actual Login.gov client certificate rotation remains open.
