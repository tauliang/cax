<!-- cax-idme-mvp-2026-10-31:MVP -->
## Outcome

Deliver a private CAX MVP using deployment-selected Login.gov or ID.me sandbox authentication, Go backend services, a static React/TypeScript frontend, and two simulated agencies. The person can explicitly select/consent to services, see status, launch a protected resource, submit/cancel access requests, and observe agency-owned approval and revocation.

Scope updated October 31, 2026: Login.gov sandbox basic sign-in plus the existing ID.me sandbox integration and two simulated agencies. ID.me live-provider work remains on hold; its unmet criteria stay visible. The backlog has eight epics and 28 stories. Issue creation does not indicate implementation completion.

## Epic roadmap

- [ ] #2 (E1: Foundation and external integration readiness)
- [ ] #3 (E2: Sandbox authentication and identity gateway)
- [ ] #4 (E3: Catalog consent and recommended bundles)
- [ ] #5 (E4: Simulated agencies and agency authorization)
- [ ] #6 (E5: CAX routing status and failure handling)
- [ ] #7 (E6: Citizen dashboard and protected launch)
- [ ] #8 (E7: Integrated security privacy and conformance)
- [ ] #9 (E8: Private deployment efficiency and handoff)

## Architecture and global constraints

- Use Go for backend services and React/TypeScript compiled to static frontend assets. Pin supported dependency versions at implementation.
- Enable one signed deployment-selected provider: Login.gov sandbox basic sign-in (`openid` / `urn:acr.login.gov:auth-only`) or the existing ID.me sandbox. Local provider fixtures are test-only and rejected by staging; production identity-provider endpoints remain forbidden.
- Use two visibly simulated agencies with synthetic records; no live agency connection, real eligibility adjudication, or production identity-provider use is in scope.
- Run the federation gateway and CAX as separate processes with separate keys, service identities, session stores, and logs. CAX receives an opaque identity-context handle, never upstream subjects, profiles, or tokens.
- Use distinct agency-specific subjects. Sign gateway assertions, encrypt them to the destination agency, and bind them to the permitted audience, resource, action, purpose, request nonce, and authenticated internal caller.
- Keep account mappings, requests, grants, policy, and business audit at each agency. Every protected action requires a current agency decision; cached tiles never grant access.
- Keep selected-service, consent, and status data only for the active CAX session. Bounded in-memory gateway/CAX stores have TTL eviction and no disk snapshots. Restart requires login; one instance per application is the MVP limit.
- Defaults: login transaction 5 minutes; session 15 minutes idle/60 minutes absolute; assertion maximum 60 seconds; launch code maximum 30 seconds/single use; status cache maximum 120 seconds, also bounded by agency validity, session expiry, and consent expiry.
- Use actual provider token lifetimes and only verified assurance/freshness evidence. Unknown evidence cannot satisfy a stronger policy. Discard upstream tokens after required validation/retrieval; no offline access or refresh-token retention.
- Separate tile selection, status retrieval, attribute release, and transaction consent. Bundle activation recommends services and cannot create entitlements.
- Exclude tokens, subjects, identity attributes, consent contents, and request bodies from CAX telemetry. Redact login and launch codes at the ingress and application layers.
- Use the internal documented CAX assertion contract and established JOSE libraries. This MVP does not claim a general OAuth authorization server, complete RFC 8693 support, or provider-issued agency access tokens.

### Login.gov protocol constraints

- Sign token requests using RS256 private-key JWT assertions with `iss=sub=client_id`, the pinned token endpoint audience, a new unpredictable JTI and 60-second expiry. Do not inherit ID.me shared-secret/PKCE assumptions.
- Make client ID, exact sandbox issuer/callback, public certificate, gateway private-key file, scope and ACR configurable. Pin public values in signed configuration and validate certificate/key match, validity and key permissions before discovery.
- Strictly match the actual Login.gov discovery issuer `https://idp.int.identitysandbox.gov/`, including its slash, and validate returned ID tokens, nonce, audience, timestamps and supplied token/code hashes.
- Keep provider tokens and identity in the gateway; agency subjects include the selected CSP/verified issuer. Agencies pin that CSP; no browser switching, email-based linking or cross-provider grant reuse.
- Treat basic sign-in as authentication only. Missing assurance/freshness remains unknown; neither successful login nor requested ACR grants agency access.
- Require >=85% aggregate Go statement coverage and >=85% frontend statements/branches/functions/lines. Ordinary CI uses synthetic profiles; opt-in real-sandbox tests never enter credentials or automate MFA.

## Delivery milestones

| Milestone | Planning window | Demonstration |
| --- | --- | --- |
| M1 | Weeks 1-2 | Contracts, configured-provider sandbox sign-in, essential consent, and a protected first agency service. |
| M2 | Weeks 3-4 | Two independent agencies, full consent/bundle behavior, current status, and agency-owned request lifecycle. |
| M3 | Weeks 5-6 | Dashboard, browser-bound launch, request decisions, accessibility, and shared-device behavior. |
| M4 | Weeks 7-8 | Security/privacy evidence, real sandbox acceptance, private staging, measured footprint, and handoff. |

The 6-8 week planning range assumes two experienced engineers with part-time accessibility, security, and QA support. External identity-provider onboarding/approval lead time is additional. No calendar due dates or individual assignments are committed. M1 can demonstrate a vertical slice before every story in a larger epic is finished; issue milestones indicate each story's full acceptance target.

## Dependency guide

Start E1.1 (provider-specific sandbox profiles) and E1.2 (provider-independent contracts) in parallel. E1.3 establishes the implementation environment. Identity assertions enable agency enforcement; consent plus agency contracts enable routing; routing enables the complete citizen journey. Platform work starts after scaffolding and proceeds alongside features. Security and privacy tests accompany each feature, with E7 as the final integrated verification gate.

Every story contains linked Blocked by and Blocks lists; native GitHub dependencies enforce the same directed acyclic graph. Epics contain cross-epic input/output handoffs. The hierarchy is roadmap -> epics -> stories; parent/child relationships are not blocking dependencies.

## Release acceptance criteria

- [ ] A real ID.me sandbox user completes the documented catalog/sign-in/selection/consent/status/request/approval/launch/revocation/logout journey.
- [ ] Both agencies use distinct stable subjects, independent keys/data/policies, and synthetic records with visible simulation notices.
- [ ] Unselected/unconsented agencies receive no call or assertion, and withdrawal stops new work and rejects late results.
- [ ] Request submissions are idempotent, owned by the correct subject, cancellable, and rediscovered from the agency after a new explicit connection.
- [ ] Approval changes status and revocation blocks the next protected operation even with an active cached tile.
- [ ] CAX cannot decrypt identity assertions and stores no durable citizen profile, entitlement graph, or agency workflow record.
- [ ] Outage, unknown/insufficient assurance, denial, pending work, and required action remain distinct user outcomes.
- [ ] Logout/expiry/withdrawal/restart and shared-device tests prove the required retention behavior.
- [ ] Security/privacy/conformance cases pass and the implemented journey passes keyboard, screen-reader, and automated accessibility review.
- [ ] Private deployment, rollback, key rotation/account continuity, measured resource budgets, and independent engineer handoff have documented evidence.

### Login.gov release acceptance

- [x] A real Login.gov sandbox account completes human-operated MFA, validated token exchange and return to CAX, followed by explicit consent, both simulated agency status checks, request/cancellation and local logout.
- [x] Four opt-in real-sandbox E2E checks cover anonymous boundaries, registered authorization parameters, forged/inactive callbacks and the branded sign-in/cancellation/replay flow with sanitized evidence.
- [ ] Complete actual Login.gov repeat-login/second-account isolation and the remaining approval/protected-launch/revocation scenarios; local mocks remain separate evidence.
- [ ] Complete actual registered-client certificate rotation, private staging/rollback/shutdown, provider-specific workload measurement and independent human handoff.

These criteria extend the existing ID.me requirements; they do not mark ID.me live acceptance complete or remove its hold. The exact expanded criteria are versioned in [docs/stories](https://github.com/tauliang/cax/tree/feat/mvp/docs/stories).

## Deferred scope

Providers beyond Login.gov and ID.me, live agencies/benefit adjudication, production identity-provider use, inferred demographics, household/guardian delegation, persistent service preferences, shared-signal delivery, notifications, mobile apps, a graphical admin console, and production approval/compliance work remain outside this MVP.

## Working agreement

Implement one reviewable story or usable vertical slice at a time. Test the acceptance and negative paths owned by that story; attach evidence before closing. Use the existing cross-dependencies to sequence work. Keep partner secrets and personal data out of GitHub. Administrative/operator actions stay with the agencies; software language or a successful sandbox login does not establish eligibility, assurance certification, or a measured carbon reduction.


## Implementation progress (October 31, 2026)

Working MVP pushed to [`feat/mvp`](https://github.com/tauliang/cax/tree/feat/mvp). [README](https://github.com/tauliang/cax/blob/feat/mvp/README.md), [28-story acceptance ledger](https://github.com/tauliang/cax/blob/feat/mvp/docs/acceptance.md), [verification](https://github.com/tauliang/cax/blob/feat/mvp/docs/verification.md), and [footprint evidence](https://github.com/tauliang/cax/blob/feat/mvp/docs/footprint-baseline.md).

The expanded 28-story ledger records **218/245 verified criteria**, with evidence scope stated for local fixtures versus the human-assisted real Login.gov walkthrough. The earlier 180/201 count described the ID.me-era checklist before Login.gov requirements were added. Backend statement coverage is 88.38%; 44 frontend tests pass with statements 93.35%, branches 90.23%, functions 95.72%, lines 98.68%. Earlier native/container and workload reports remain historical evidence, not newly performed Login.gov performance tests.

Real Login.gov sign-in/MFA, explicit consent, both agency status checks, simulated request/cancel and logout passed. Four automated live pre-login/cancellation/callback checks also pass. See the [expanded acceptance ledger](https://github.com/tauliang/cax/blob/feat/mvp/docs/acceptance.md), [Login.gov requirements/evidence](https://github.com/tauliang/cax/blob/feat/mvp/docs/logingov-acceptance.md), and [sanitized live results](https://github.com/tauliang/cax/blob/feat/mvp/docs/evidence/2026-10-31/logingov-live-prelogin.json).

Still open: ID.me partner profile and real walkthrough (on hold), real Login.gov repeat-login/second-account/full protected-action and certificate-rotation checks, human screen-reader/deployed privacy checks, private staging/rollback/shutdown, Login.gov-profile workload measurement, independent handoff and hosted CI billing eligibility. No billing setting was changed; a mock does not satisfy a live-provider gate. Stories and epics remain open while their criteria/dependencies are unmet.
