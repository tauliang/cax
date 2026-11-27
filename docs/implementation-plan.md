# CAX ID.me MVP Implementation Plan

> Historical baseline: the current implementation also supports configurable Login.gov basic sign-in and four simulated services in retirement and college-student bundles. The [college demo extension](college-student-demo.md) supersedes the original two-service/one-bundle limit below; existing two-service signed deployments remain supported.

> For agentic workers: implement this plan story by story using superpowers:executing-plans. Steps use checkbox syntax for tracking. Each story is a small reviewable change; run its acceptance checks before committing.

**Goal:** Deliver a private CAX demonstration in which a person authenticates through the real ID.me sandbox, selects services from two simulated agencies, grants scoped consent, views current service status, completes a protected launch, and follows an agency-owned access request through approval and revocation.

**Architecture:** A Go federation gateway handles ID.me, identity context, and agency-specific assertions. A separate Go CAX application serves the TypeScript frontend, coordinates consent and agency calls, and composes session-only dashboard status. Two Go agency simulators own synthetic accounts, access decisions, requests, and audit records.

**Tech Stack:** Go; React and TypeScript with Vite; Go net/http; an OIDC client such as coreos/go-oidc with golang.org/x/oauth2; go-jose for signed and encrypted envelopes; OPA embedded in each simulated agency; PostgreSQL with a separate database and role for each simulated agency; Docker Compose; Playwright and axe-core. Select supported releases and pin dependencies when implementation starts.

**Spec:** Citizen_Access_Exchange_Federated_Authorization_Architecture.docx, with the scope refinement explicitly chosen on October 31, 2026: ID.me sandbox plus two simulated agencies. The decisions below are proposed MVP implementation defaults, not statements about existing code or ID.me partner entitlements.

## Global Constraints

- ID.me is the only enabled upstream CSP in the deployed MVP. A local OIDC fixture provider exists only in automated tests.
- Two clearly labeled simulated agencies use synthetic records. They do not connect to SSA, CMS, IRS, or any live government service.
- The gateway and CAX run as separate processes with separate keys, storage, service identities, and logs. The single demo operating team is an MVP limitation; independent operational administration belongs to a later production design.
- CAX receives an opaque authentication-context handle and the minimum routing assurance summary. It receives no ID.me subject, UUID, profile, or upstream token.
- Agency subjects are stable only within the CSP-and-agency relationship. The gateway derives them with distinct agency keys and a versioned, unambiguous input encoding. Key rotation must preserve agency account continuity.
- Assertions are signed by the gateway and encrypted to the destination agency. Mutual TLS authenticates internal callers, with assertion confirmation bound to the caller certificate.
- Agencies own account mappings, authorization policy, requests, approvals, revocations, and business audit. CAX holds selected-service and consent state only for the active session.
- All protected actions receive a current agency authorization decision. Dashboard status cannot authorize a protected operation.
- Initial defaults: login transaction 5 minutes; gateway and CAX session 15 minutes idle and 60 minutes absolute; agency assertion at most 60 seconds; launch code at most 30 seconds and single use; status cache at most 120 seconds and never beyond agency validity. An assertion also cannot outlive the identity context that supports it. Confirm these defaults in the contract story before implementation.
- Use provider-returned token expirations. Discard upstream tokens when required validation or attribute retrieval is complete. Do not request offline access or retain refresh tokens for this MVP.
- Assurance mappings require observed and approved provider evidence. Missing assurance or freshness evidence is unknown and cannot satisfy a policy that requires it.
- Consent to select tiles, retrieve service status, release attributes, and execute a transaction are distinct purposes. The MVP requests no additional profile attributes unless a demonstrated flow requires them.
- One opt-in demo bundle organizes the two services. Bundle selection cannot create a grant or determine eligibility.
- Gateway and CAX session stores are bounded, process-local memory with TTL eviction and no disk snapshots. Restarting either requires a fresh login. The MVP uses one instance of each; shared session infrastructure and high availability are deferred.
- Logs exclude tokens, subjects, identity attributes, consent contents, request bodies, and stable citizen identifiers. Browser and ingress logs redact authentication and launch codes.
- No production ID.me connection, live agency integration, public launch, or representation of official government affiliation is part of this plan.

## Review Focus

1. Login replay, provider mix-up, signing-key rollover, and a provider that does not return expected nonce or assurance claims: covered by E2.1, E2.2, and E7.1.
2. A second user reusing another user's request ID, launch intent, consent reference, or context handle: covered by E2.3, E4.3, E5.2, E6.2, and E7.1.
3. A grant revoked while an active tile is cached: covered by E4.4, E5.3, and E6.2. The protected action must still fail immediately at the agency.
4. A timed-out POST retried by the frontend or router: covered by E4.3 and E5.2. The user must see one logical request, with idempotency scoped to the agency subject and operation.
5. Logout, process restart, browser back navigation, or a shared-device session exposing prior service state: covered by E2.4, E3.3, E6.4, and E7.2.

## Product Scope

The demonstration has two fictional services: Retirement Services Demo and Health Coverage Demo. Their names and every application page visibly identify them as simulations. They share one demo bundle, Retirement Planning Demo, containing editable service recommendations.

The required walkthrough is: browse the public catalog; sign in with ID.me; explicitly select and connect services; consent to status retrieval; see one active service and one requestable service; launch the active service; request access to the other; approve the request with the operator CLI; refresh the dashboard; launch the newly active service; revoke a grant; demonstrate that the next protected action is denied; sign out and verify that CAX session data disappears. After another login and explicit service selection, pending requests are rediscovered from the agency.

Included states are active, pending, action_required, suspended, expired, unconnected, and unavailable. Authorization effects are allow, deny, assurance_required, action_required, and indeterminate. Service state and authorization effect are separate fields: an outage is unavailable/indeterminate and cannot become an eligibility denial.

Deferred work includes additional CSPs, automatic demographic recommendations, real benefit adjudication, household or guardian delegation, saved cross-session service preferences, shared-signal event delivery, notifications, mobile apps, a graphical administration console, a full IGA platform, and production authorization/compliance approvals.

## Implementation Choices

Use a small Go gateway and CAX application. A full identity platform introduces capabilities the first demo does not need; a single combined identity-and-CAX process loses the design's data boundary. Existing projects are architecture references, with reuse evaluated for the selected libraries rather than copying their entire applications.

Use an internal, documented assertion-issuance API for the agency simulators, with standard JOSE formats and mature libraries. This is a limited CAX demonstration contract. It does not claim that ID.me supports agency token exchange or that the MVP implements a general OAuth authorization server or a complete RFC 8693 service.

Keep the browser on a same-origin CAX frontend and backend-for-frontend. The frontend gets a secure opaque session cookie and sanitized display responses. The gateway performs the ID.me callback on its own origin, then returns a single-use, browser-flow-bound completion code to CAX for server-side redemption. Separate origins and service credentials prevent application code from sharing identity session state accidentally.

Keep configuration in versioned files. The gateway verifies a signed provider/agency trust manifest; CAX verifies its public catalog and routing manifest. CAX has no access to gateway derivation or decryption keys. Metadata includes agency owner, accepted CSP, endpoints, assurance requirements, signing/encryption keys, allowed actions, support route, and validity. Changes pass CI and deployment review; an admin UI is unnecessary for this release.

## Proposed Repository Layout

```text
cax/
  api/                         OpenAPI contracts and schemas
  cmd/gateway/                 ID.me integration and assertion service
  cmd/cax/                     Portal backend and static frontend host
  cmd/mock-agency/             One executable, two isolated deployments
  cmd/democtl/                 Local demo fixture and review operations
  internal/gateway/            OIDC, identity context, subjects, JOSE
  internal/cax/                Consent, routing, status composition
  internal/agency/             Requests, authorization, protected resources
  internal/contracts/         Shared transport types, no global user model
  web/                        React and TypeScript application
  config/                     Public catalog and trust-manifest templates
  policies/                   Independent policies for each mock agency
  migrations/                 Agency database migrations
  tests/                      Contract, end-to-end, and failure tests
  deploy/                     Compose and private staging configuration
  docs/                       Architecture decisions and runbooks
```

This is a proposed standalone CAX monorepo. Reusing code from the existing Go identity project requires a targeted code and license review; no changes to that repository are assumed.

## Contract Baseline

The public portal API provides catalog discovery, authentication initiation/completion, session state, consent, service connection, dashboard status, launch initiation, request submission/status/cancellation, and logout. Identity claims are absent from its schemas.

The gateway's internal interface issues an encrypted agency assertion for an authenticated CAX caller, an opaque identity-context handle, a permitted agency/service/action, a current signed consent manifest, and a request nonce. The gateway verifies both caller authorization and consent scope. CAX cannot choose or overwrite the subject, issuer, assurance, or authentication time.

The assertion contains the gateway issuer, one agency audience, the agency pairwise subject, CSP ID, supported assurance evidence with provenance and mapping version, authentication freshness when verified, resource, action, purpose, expiry, unique ID, request nonce, and caller certificate confirmation. The full signed payload is encrypted to the agency. Limit payload size and algorithm choices; do not accept token-supplied key URLs.

Agency endpoints follow the CAX architecture: POST /federation/v1/access-status:batch, POST /federation/v1/authorize, POST /federation/v1/access-requests, GET /federation/v1/access-requests/{opaque_id}, POST /federation/v1/access-requests/{opaque_id}/cancel, and a narrowly scoped launch-intent endpoint. The API contract defines request ownership, idempotency, cancellation races, error semantics, and versioning before implementation.

Agency responses are authenticated, schema-validated, and correlated with the caller, service, request nonce, and current query. Return only display status, permitted actions, a sanitized reason code, policy version, validity, and an opaque agency decision/request reference. No agency pairwise subject or synthetic case evidence enters a CAX response. A reference is a locator and cannot confer access by itself.

## Epics and Stories

Each story below is a reviewable unit with a deliverable and acceptance conditions. Backend and UI work for a single behavior can be committed separately when each change leaves the main branch usable. Security controls belong in the owning story; E7 verifies their integration.

### E1 Foundation and External Integration Readiness

**E1.1 Prove the ID.me sandbox profile.** Owner: backend lead. Capture registered redirect URLs, issuer/discovery metadata, client authentication, permitted scope, test accounts, encrypted payload requirements, stable subject behavior, PKCE, nonce behavior, reauthentication controls, and returned assurance/freshness claims. Acceptance: one real sandbox round trip works; a sanitized capability record records observations; any missing partner approval is named with its owner. A community-verification scope cannot be treated as identity-proofing or authentication assurance. Files: docs/idme-sandbox-profile.md and tests/provider-capabilities/. Depends on ID.me partner access.

**E1.2 Establish contracts and data boundaries.** Owner: backend lead. Produce OpenAPI schemas, trust-manifest schemas, a claim allowlist, status/effect enums, and explicit token/session defaults. Acceptance: generated Go and TypeScript types agree; public schemas contain no upstream subjects/tokens; malformed status responses fail contract validation. Files: api/, internal/contracts/, web/src/api/. The provider-independent contract can proceed alongside E1.1; final provider-specific values depend on its findings.

**E1.3 Create the development and CI baseline.** Owner: backend/platform engineer. Add independently runnable gateway, CAX, and agency commands; frontend build; Compose; unit and contract checks; dependency and secret scanning. Acceptance: a fresh checkout starts the local stack using test fixtures and CI builds every component. Fixture OIDC configuration is rejected in staging mode. Files: cmd/, web/, deploy/compose.yaml, build scripts, CI configuration. Depends on E1.2.

### E2 ID.me Authentication and Identity Gateway

**E2.1 Authenticate through ID.me.** Owner: backend engineer. Implement full-page authorization code flow with PKCE S256, random state, transaction binding, registered redirects, and nonce validation where supported by the confirmed profile. Acceptance: real ID.me sandbox login works; cancellation recovers; wrong state, reused code, wrong issuer/audience, invalid signature, expired tokens, and expired transactions fail. Unsupported provider behavior requires an explicit standards-based resolution in E1.1, never a disabled validation check. Files: internal/gateway/idme/, cmd/gateway/. Depends on E1.

**E2.2 Validate claims and assurance.** Owner: backend engineer. Validate discovery, issuer, keys, algorithms, audience/authorized party, expiry, the confirmed profile's nonce requirements, and any needed UserInfo subject consistency. Map only verified evidence; discard unnecessary attributes. Acceptance: key rollover works through a bounded JWKS cache; unknown assurance fails higher-assurance policy; a successful login alone never becomes an asserted IAL2/AAL2. Files: internal/gateway/claims/, internal/gateway/assurance/. Depends on E2.1.

**E2.3 Isolate agency subjects and assertions.** Owner: backend engineer. Derive stable agency-specific subjects and issue signed, encrypted, audience/action/purpose-bound assertions over mTLS. Acceptance: the same person has different subjects at A and B; repeat login preserves each agency mapping; A cannot decrypt B's assertion; an expired, replayed, wrong-audience, or wrong-caller assertion fails. CAX cannot change the subject or decrypt it. Files: internal/gateway/subjects/, internal/gateway/assertions/, internal/agency/trust/. Depends on E2.2 and E1.2.

**E2.4 Manage private application sessions.** Owner: backend engineer. Add opaque HttpOnly/Secure cookies, CSRF protection, session rotation, TTL eviction, logout, and gateway/CAX context revocation. Acceptance: logout invalidates linked internal contexts and local demo-agency launch sessions; process restart requires login; no tokens enter localStorage or display APIs; expired consent/contexts cannot issue assertions. Local logout is not described as global ID.me logout. Files: internal/gateway/session/, internal/cax/session/, web/src/session/. Depends on E2.1.

### E3 Catalog Consent and Recommended Bundles

**E3.1 Publish the two-service catalog.** Owner: frontend/backend engineers. Load validated versioned catalog and integration metadata. Acceptance: each service names its owner, accepted CSP ID.me, allowed actions, support link, assurance policy, and approved destination; unregistered destinations cannot be launched. Files: config/, internal/cax/catalog/, web/src/catalog/. Depends on E1.2.

**E3.2 Collect service-specific consent.** Owner: frontend/backend engineers. Let the person select services and approve a clear purpose and duration for status retrieval. Add a separate transaction confirmation. Acceptance: unselected or unconsented services cause no agency call or assertion; failed CSRF or expired consent blocks the operation. Files: internal/cax/consent/, web/src/consent/. Depends on E2.4 and E3.1.

**E3.3 Withdraw consent and clear state.** Owner: frontend/backend engineers. Allow individual disconnection and withdrawal. Acceptance: future calls stop, cached state is removed, outstanding responses are discarded, and session end removes all CAX selections and consent. The UI explains that disconnecting a tile does not cancel an agency request. Files: internal/cax/consent/, internal/cax/cache/, web/src/consent/. Depends on E3.2.

**E3.4 Activate one editable recommendation bundle.** Owner: frontend engineer. Add Retirement Planning Demo with the two simulated services. Acceptance: nothing is preselected; the person can remove either service before activation; selection creates no entitlement and supplies no transaction consent; explanation and deactivation controls work. Files: config/bundles/, web/src/bundles/. Depends on E3.1 and E3.2.

### E4 Simulated Agencies and Agency Authorization

**E4.1 Run two isolated agency services.** Owner: backend engineer. Deploy the same Go simulator as A and B using separate keys, database roles, databases, and policies. Bootstrap synthetic accounts through an agency-only enrollment fixture using verified agency subjects. Acceptance: neither agency can read the other's data; account lookup uses the agency subject, never email matching; all screens and records are marked simulation. Files: cmd/mock-agency/, internal/agency/, migrations/, deploy/. Depends on E2.3.

**E4.2 Enforce policy at the agency.** Owner: backend engineer. Embed OPA in each agency and evaluate subject, resource, action, grant state, and verified assurance/freshness. Acceptance: every protected endpoint enforces its decision; wrong subject/resource/action and insufficient assurance fail; unavailable policy evaluation fails closed. Return structured effects and policy references. Files: internal/agency/authorization/, policies/. Depends on E4.1.

**E4.3 Implement request submission status and cancellation.** Owner: backend engineer. Store agency-owned requests and expose their lifecycle through the federation contract. Acceptance: idempotent submission creates one request; only its subject can read or cancel it; cancellation versus approval is resolved atomically; the request can be rediscovered after a new CAX login without a central request record. Files: internal/agency/requests/, migrations/, cmd/democtl/. Depends on E4.2.

**E4.4 Support approval denial and revocation for the demo.** Owner: backend engineer. Provide an authenticated operator CLI with demo-only credentials to approve, deny, suspend, and revoke synthetic grants. Acceptance: citizen-facing APIs cannot perform reviewer operations; transitions retain agency decision records; revocation causes the very next protected check to fail even while a dashboard tile is cached. Files: cmd/democtl/, internal/agency/grants/, internal/agency/audit/. Depends on E4.3.

### E5 CAX Routing Status and Failure Handling

**E5.1 Compose My Services from selected agencies.** Owner: backend engineer. Obtain encrypted assertions, query only selected/consented services, validate signed agency responses, and join sanitized status with public catalog metadata. Acceptance: A's subject or payload cannot enter B's request; response nonce/audience/service mismatch is rejected; CAX stores only session-scoped display state. Files: internal/cax/router/, internal/cax/status/. Depends on E2.3, E3.2, and E4.2.

**E5.2 Route request operations safely.** Owner: backend engineer. Forward create/read/cancel operations with a fresh subject-bound assertion and scoped idempotency key. Acceptance: retrying a timed-out submission never duplicates it; another user cannot reuse its reference or idempotency key; CAX records no durable workflow body. Files: internal/cax/requests/, internal/cax/router/. Depends on E4.3 and E5.1.

**E5.3 Bound caching latency and failures.** Owner: backend engineer. Use at most four concurrent agency calls per dashboard refresh, a 2-second agency deadline, a 3-second composition deadline, and per-agency circuit state. Cache for the smaller of 120 seconds and agency validity, and never beyond session/consent expiry. Acceptance: one failed agency does not hide the other; outage is unavailable, not deny; expired status is not shown as current; repeated refreshes are rate-limited and concurrent calls coalesced. Files: internal/cax/router/, internal/cax/cache/. Depends on E5.1.

### E6 Citizen Dashboard and Protected Launch

**E6.1 Build the My Services dashboard.** Owner: frontend engineer. Implement Ready to use, Needs attention, In progress, and Explore sections with status, source, refresh time, explanation, and primary action. Acceptance: all contract states have clear text; unavailable status is distinguishable; list view and privacy masking work; public catalog remains usable when sign-in is unavailable. Files: web/src/dashboard/, web/src/catalog/. Depends on E3 and E5.1.

**E6.2 Launch a protected agency resource.** Owner: frontend/backend engineers. On launch, ask the agency for a current decision and create a short-lived single-use handoff bound to the destination browser transaction. Agency session establishment checks the challenge cookie/transaction binding and reauthorizes. Acceptance: stale tile, revoked grant, another browser/user, replayed intent, wrong destination, and insufficient assurance cannot launch. Identity assertions and access tokens remain on server channels; any opaque completion code is redacted from logs and cannot be used without its bound browser transaction. Files: internal/cax/launch/, internal/agency/launch/, web/src/launch/. Depends on E4.2, E4.4, and E5.1.

**E6.3 Show request progress and next actions.** Owner: frontend engineer. Add request confirmation, pending status, cancellation, approval refresh, denial explanation, and agency support route. Acceptance: refresh after CLI approval enables launch; cancellation and errors leave the correct state; duplicate clicks create one request; unknown outcomes show a recoverable status. Files: web/src/requests/, web/src/dashboard/. Depends on E5.2 and E6.1.

**E6.4 Make the complete journey accessible and safe on shared devices.** Owner: frontend engineer with accessibility reviewer. Target WCAG 2.2 AA for the implemented journey using accessible components, keyboard focus, announcements, responsive layout, and clear session-expiry messages. Acceptance: keyboard and screen-reader walkthroughs pass; axe checks have no serious/critical findings; signout/back navigation does not restore sensitive tiles; identity and private API responses use Cache-Control no-store. Files: web/src/, tests/accessibility/, internal/cax/http/. Depends on E6.1-E6.3.

### E7 Integrated Security Privacy and Conformance

**E7.1 Verify the trust boundary and failure matrix.** Owner: security reviewer/backend engineer. Add integration cases for wrong issuer, key rollover, token replay, audience/action substitution, caller certificate mismatch, cross-user access, login/launch CSRF, SSRF through catalog endpoints, oversized payloads, policy failure, and expired configuration. Acceptance: each case fails safely with a redacted, useful error and a valid path still works. Exercise gateway key/certificate rotation and prove agency account continuity. Files: tests/security/, tests/contracts/, docs/threat-model.md. Depends on owning stories E2-E6.

**E7.2 Verify retention and telemetry boundaries.** Owner: backend engineer/reviewer. Check API payloads, browser storage, traces, logs, caches, crash settings, and persistent stores with synthetic canary identifiers. Acceptance: no upstream token, subject, or identity attribute appears in CAX; logout/restart removes session data; no identity-and-authorization telemetry join is created; no response received after withdrawal repopulates cache. Files: tests/privacy/, docs/data-inventory.md, logging configuration. Depends on E2.4, E3.3, E5, and E6.4.

**E7.3 Run the real-provider acceptance walkthrough.** Owner: QA/backend engineer. Automate repeatable journeys against the local provider fixture, then run a controlled real ID.me sandbox smoke test using authorized test accounts. Acceptance: record evidence for the full product walkthrough and both agencies; clearly distinguish synthetic assurance test cases from claims actually returned by ID.me. CI does not automate real verification steps or depend on daily external sandbox availability. Files: tests/e2e/, docs/demo-script.md. Depends on E1.1 and E2-E6.

### E8 Private Deployment Efficiency and Handoff

**E8.1 Deploy reproducibly to private staging.** Owner: platform/backend engineer. Build small Go images and static frontend assets; configure TLS, service mTLS, secrets, health endpoints, and separate runtime permissions. Acceptance: a fresh private deployment and rollback work; signing/derivation/encryption keys are absent from images and source; production ID.me endpoints are rejected by the sandbox deployment profile. Files: deploy/, CI configuration, docs/deployment.md. Depends on E1.3 and functional stories.

**E8.2 Measure the footprint and reduce idle work.** Owner: backend/frontend engineers. Establish proposed budgets: at most 1 GiB combined resident memory for gateway, CAX, and two agency processes at the benchmark load, excluding PostgreSQL and test tools; at most 200 KiB compressed initial first-party JS/CSS; warmed local status API p95 at most 300 ms at 20 requests/second with 200 active synthetic sessions. Run a reproducible 10-minute benchmark and report latency, CPU time, memory, bytes, cache hits, and agency calls. Measure idle baseline separately. External ID.me time is reported separately. Acceptance: budgets pass or a measured exception and remediation are recorded; background polling is absent; unchanged reference metadata is cached; staging shuts down on a schedule. Resource measurements are proxies; carbon estimates require hosting energy/carbon data and system boundaries, including external ID.me activity. Files: tests/performance/, web build configuration, docs/footprint-baseline.md. Depends on E5, E6, and E8.1.

**E8.3 Deliver the operational handoff.** Owner: engineering lead. Provide setup, fixture enrollment, approved sandbox configuration, reset, logout behavior, key rotation, failure injection, benchmark, rollback, and demo instructions. Acceptance: another engineer runs the walkthrough from a fresh checkout; limitations list the single-instance session model, simulated agencies/assurance, absent shared signals, and remaining production work. Files: README.md, docs/runbooks/, docs/mvp-acceptance.md. Depends on E7 and E8.1-E8.2.

## Delivery Sequence and Estimate

Plan for 6-8 calendar weeks with two experienced engineers and part-time design/accessibility, QA, and security review. This is a planning range, conditional on sandbox access and the E1.1 findings; procurement or partner onboarding lead time is additional. A solo engineer should plan approximately 10-14 weeks with the same external review support. Refine the range after the real-provider spike and first working slice.

| Milestone | Suggested window | Demonstrable result |
| --- | --- | --- |
| M1 Contracts and real sign-in | Weeks 1-2 | E1, essential E2, first simulator: ID.me sandbox login and one protected service work end to end with scoped consent. |
| M2 Two agencies and consent | Weeks 3-4 | E3, E4, E5: independent subjects, status composition, partial outage handling, and agency-owned request lifecycle. |
| M3 Citizen journey | Weeks 5-6 | E6 plus integrated E7 checks: dashboard, bundle activation, request approval/cancellation, protected launch, and revocation demonstrated. |
| M4 Private demo release | Weeks 7-8 | E7 and E8 complete: security/privacy evidence, accessibility review, measured footprint, staging deployment, and handoff. |

Dependencies: E1 enables E2; E2.3 enables E4; E3 and E4 enable E5; E5 enables the complete E6 journey. E7 checks are developed with their owning stories. E8 deployment work starts early, then closes against the finished journey. Avoid waiting until a whole epic is complete to integrate the first service.

## Per Story Engineering Workflow

- [ ] Confirm the consuming and producing OpenAPI types and the relevant global constraints.
- [ ] Add the meaningful behavior/contract/security test named by the story; verify the failure before implementation when the behavior is new.
- [ ] Implement the smallest vertical change and any migration or UI needed to make it usable.
- [ ] Run the affected Go, TypeScript, policy, contract, and browser checks; run a live sandbox check only when the integration changed.
- [ ] Review the diff and data exposure, document any interface change, and commit the story or independently usable part.

Proposed verification commands, established by E1.3: `go test ./...`, `go test -race ./...`, `npm --prefix web run typecheck`, `npm --prefix web run test`, `npm --prefix web run build`, `npm --prefix web run test:e2e`, and an agency policy test command. These are future repository commands, not checks already run in this planning turn.

## MVP Exit Criteria

- [ ] A real ID.me sandbox user completes the entire documented walkthrough.
- [ ] Two agency simulators have distinct stable subjects, independent records, keys, and policies.
- [ ] An unselected or unconsented agency receives no request or assertion.
- [ ] A person can submit, rediscover, and cancel their agency request; another user cannot access it.
- [ ] Agency approval changes status; revocation blocks the next protected action even with cached status.
- [ ] CAX cannot decrypt agency identity assertions and retains no durable citizen or entitlement graph.
- [ ] Outage, insufficient assurance, policy denial, and pending work produce distinct user outcomes.
- [ ] Logout, expiry, withdrawal, and restart pass the retention and browser tests.
- [ ] The implemented journey passes automated and manual accessibility checks.
- [ ] Private staging, rollback, key rotation, reproducible benchmarks, and handoff are complete.

## Sources for Implementation

- ID.me OIDC overview and PKCE support: https://docs.id.me/guides/oidc/overview
- ID.me partner configuration, redirect registration, and environment separation: https://docs.id.me/guides/open-id-connect/configuration
- ID.me discovery, authorization, token validation, and claim examples: https://docs.id.me/guides/open-id-connect/integration
- ID.me PKCE: https://docs.id.me/guides/oidc/pkce
- Go OIDC client: https://github.com/coreos/go-oidc
- Go JOSE implementation: https://github.com/go-jose/go-jose
- OPA and Go integration: https://github.com/open-policy-agent/opa
- WCAG 2.2: https://www.w3.org/TR/WCAG22/
- Government authorization and delegation reference: https://github.com/Altinn/altinn-auth
- Citizen portal reference: https://github.com/nl-portal/nl-portal

Source material describes available protocols and components. Partner-specific scope, claims, assurance, encryption, and account permissions are confirmed by E1.1 rather than assumed from documentation examples.
