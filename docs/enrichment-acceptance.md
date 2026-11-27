# Enrichment acceptance evidence

Scope: E9–E13 / roadmap [#39](https://github.com/tauliang/cax/issues/39), 15 stories and 169 new criteria. All 15 stories have local implementation on `feat/enrichment`; real/manual/external acceptance remains open where listed. This map distinguishes automated implementation evidence from real/manual/external acceptance. A checkbox is checked only after its named evidence exists.

The owner deferred checks requiring a second authorized sandbox account and
deployment validation while no staging or production target exists. Those
checks retain their open status. The remaining one-account and independent
review gates are tracked below.

## Story delivery

| Story | Task | Implementation/automated evidence | Real/manual/external evidence |
| --- | --- | --- | --- |
| [E9.1](stories/E9.1.md) | T01 | Verified: role/API/migration/UI/native/Compose; [evidence](evidence/enrichment/E9.1.md) | Owning reviewer queue, citizen denials and scoped payload privacy verified with the signed-in sandbox account. |
| [E9.2](stories/E9.2.md) | T04 | Verified: versioned transactions, agency information flow and native synthetic journeys; [evidence](evidence/enrichment/E9.2.md) | Approval/launch, denial and information/cancellation verified with one real account; second-account isolation remains open. |
| [E9.3](stories/E9.3.md) | T06 | Verified: finite UTC grants, versioned access reviews, migration/races and native stale-access denial; [evidence](evidence/enrichment/E9.3.md) | Live activation, protected access, suspension, resumption, expiry, revocation and repeat-login continuity verified. The story owner accepted the paired clock evidence. |
| [E10.1](stories/E10.1.md) | T02 | Verified: signed v4/five bundles, anonymous/native/legacy Compose preservation; [evidence](evidence/enrichment/E10.1.md) | Real signed-out discovery, service requirements and public privacy verified. Live policy enforcement is recorded under E11.1. |
| [E10.2](stories/E10.2.md) | T05 | Automated criteria verified; [evidence](evidence/enrichment/E10.2.md) | Five-bundle real consent verified with agency counts; account-switch isolation remains open. |
| [E10.3](stories/E10.3.md) | T07 | Automated scope verified | Live Login.gov return and recovery focus verified. Independent screen-reader and second-account gates remain open. |
| [E11.1](stories/E11.1.md) | T03 | Verified: private evidence, signed action policy, freshness, generated contracts and native stack; [evidence](evidence/enrichment/E11.1.md) | Registered claim observation and live agency policy outcomes verified. |
| [E11.2](stories/E11.2.md) | T08 | Verified locally: bound continuation, same-account replacement, recovery, fresh decision and explicit reconfirmation; [evidence](evidence/enrichment/E11.2.md) | Registered auth-only redirect, cancellation and MFA return verified. Basic policy passed; stronger continuation was blocked. Two-account continuation isolation remains open. |
| [E11.3](stories/E11.3.md) | T09 | Verified locally: explicit synthetic mapping, rejection/authority matrices and nine native browser cases; [evidence](evidence/enrichment/E11.3.md) | The live auth-only upgrade rejection and basic-versus-strong access cases passed. |
| [E12.1](stories/E12.1.md) | T10 | Verified locally: private consent leases, subscription lifecycle, atomic bounded outbox and authenticated receiver boundary; [evidence](evidence/enrichment/E12.1.md) | Actual Login.gov LG01–LG03 verified. |
| [E12.2](stories/E12.2.md) | T11 | Automated implementation and LG03 documentary scope verified | Real approval/revocation reflected on next CAX interaction; delayed delivery and second-account isolation remain open. |
| [E12.3](stories/E12.3.md) | T12 | Local failure/recovery proof delivered | Actual Login.gov agency outage and recovery verified. Second-account isolation after late delivery remains open. |
| [E13.1](stories/E13.1.md) | T13 | Verified: executable seven-profile wire matrix and reference; [evidence](evidence/enrichment/E13.1.md) | Documentary and offline evidence plus human-assisted auth-only and account continuity verified. |
| [E13.2](stories/E13.2.md) | T14 | AC01–08 verified locally; [evidence](evidence/enrichment/E13.2.md) | Registered Login.gov return during a delivery hold verified. Second-account isolation after scoped reset remains open. |
| [E13.3](stories/E13.3.md) | T15 | [Hosted and standard Compose verification passed](evidence/enrichment/E13.3.md) on the corrected revision. | Human and private-environment evidence pending |

The [November 8 sandbox and fixture record](evidence/enrichment/nov8-logingov-acceptance.md) links the current results and remaining dependencies.

## Criterion evidence

The [source matrix](superpowers/plans/2026-10-31-demo-v2-requirements.csv) retains exact criterion text and proposed verification. The entries below distinguish recorded results from pending acceptance.

### E9.1

- [x] **E9.1.AC01** — Reviewer origin/API/asset separation contract test. Evidence: [E9.1](evidence/enrichment/E9.1.md), native and Compose synthetic profiles.
- [x] **E9.1.AC02** — Viewer/reviewer/admin server role matrix and private seeded-credential staging rejection. Evidence: [E9.1](evidence/enrichment/E9.1.md), native and Compose synthetic profiles.
- [x] **E9.1.AC03** — Citizen cookie/header/role substitution mutation denial. Evidence: [E9.1](evidence/enrichment/E9.1.md), native and Compose synthetic profiles.
- [x] **E9.1.AC04** — Cross-agency queue/record enumeration and mutation denial. Evidence: [E9.1](evidence/enrichment/E9.1.md), native and Compose synthetic profiles.
- [x] **E9.1.AC05** — Reviewer cookie/CSRF/idle/absolute/logout/no-store browser/API cases. Evidence: [E9.1](evidence/enrichment/E9.1.md) and [reviewer expiry follow-up](demo-v2-accessibility.md).
- [x] **E9.1.AC06** — Paginated filtered minimal queue schema and privacy-canary tests. Evidence: [E9.1 and the current-filter regression tests](evidence/enrichment/E9.1.md).
- [x] **E9.1.AC07** — Unknown-login audit plus privileged success/denial attribution tests. Evidence: [E9.1](evidence/enrichment/E9.1.md), native and Compose synthetic profiles.
- [x] **E9.1.AC08** — Fresh/populated native and Compose reviewer provisioning/environment tests. Evidence: [E9.1](evidence/enrichment/E9.1.md), native and Compose synthetic profiles.
- [x] **E9.1.LG01** — Human real-citizen request visible only in owning reviewer queue. Evidence: [signed-in sandbox run](evidence/enrichment/E13.2/pr60-real-signed-in.md).
- [x] **E9.1.LG02** — A real Login.gov citizen received 401 at all nine protected reviewer routes. [Evidence](evidence/enrichment/E9.1-logingov-reviewer-denial.md).
- [x] **E9.1.LG03** — The actual CAX and reviewer payload scans passed and reviewer references were agency-local. [Evidence](evidence/enrichment/E9.1-logingov-reviewer-privacy.md).

### E9.2

- [x] **E9.2.AC01** — Request state transition table and v1/v2 compatibility cases. Evidence: [E9.2](evidence/enrichment/E9.2.md).
- [x] **E9.2.AC02** — Owner response/cancel versus reviewer decision role matrix. Evidence: [E9.2](evidence/enrichment/E9.2.md).
- [x] **E9.2.AC03** — Decision+grant+audit transaction/idempotency/version rollback tests. Evidence: [E9.2](evidence/enrichment/E9.2.md).
- [x] **E9.2.AC04** — Approval/cancellation and competing-reviewer one-winner PostgreSQL races. Evidence: [E9.2](evidence/enrichment/E9.2.md).
- [x] **E9.2.AC05** — Mapped applicant/reviewer self-approval denial test. Evidence: [E9.2](evidence/enrichment/E9.2.md).
- [x] **E9.2.AC06** — Prompt/response size/schema bounds; agency-page ownership; CAX body/attachment rejection. Evidence: [E9.2](evidence/enrichment/E9.2.md).
- [x] **E9.2.AC07** — Public progress schema/copy privacy and denial/unavailable/assurance distinction. Evidence: [E9.2](evidence/enrichment/E9.2.md).
- [x] **E9.2.AC08** — Logout/reconnect rediscovery; withdrawal and stale-response race cases. Evidence: [E9.2](evidence/enrichment/E9.2.md).
- [x] **E9.2.LG01** — Human real-user request/reviewer approval/current launch journey. Evidence: [signed-in sandbox run](evidence/enrichment/E13.2/pr60-real-signed-in.md).
- [x] **E9.2.LG02** — Human real-provider denial/information/cancel journey. Evidence: [signed-in sandbox run](evidence/enrichment/E13.2/pr60-real-signed-in.md).
- [ ] **E9.2.LG03** — A repeat sign-in preserved the original agency request after fresh consent. Request reference and idempotency key isolation across a second account remain open. [Evidence](evidence/enrichment/E13.2/pr60-real-signed-in.md).

### E9.3

- [x] **E9.3.AC01** — UTC schedule interval and exact start/expiry boundary tests. Evidence: [E9.3](evidence/enrichment/E9.3.md).
- [x] **E9.3.AC02** — Cached tile and existing resource session current-policy denial cases. Evidence: [E9.3](evidence/enrichment/E9.3.md).
- [x] **E9.3.AC03** — Suspend/resume rules and terminal-grant fresh-approval test. Evidence: [E9.3](evidence/enrichment/E9.3.md).
- [x] **E9.3.AC04** — Due-review item uniqueness; keep/no-extension and explicit reapproval cases. Evidence: [E9.3](evidence/enrichment/E9.3.md).
- [x] **E9.3.AC05** — Grant/review/expiry version/idempotency and concurrent mutation tests. Evidence: [E9.3](evidence/enrichment/E9.3.md).
- [x] **E9.3.AC06** — Sanitized deadline schema; next-boundary cache-validity cases. Evidence: [E9.3](evidence/enrichment/E9.3.md).
- [x] **E9.3.AC07** — Independent security/business-clock property tests. Evidence: [E9.3](evidence/enrichment/E9.3.md).
- [x] **E9.3.AC08** — Populated database migration/restart and timer-independent due evaluation. Evidence: [E9.3](evidence/enrichment/E9.3.md).
- [x] **E9.3.LG01** — Live scheduled activation, protected access, expiry, suspension, resumption and revocation verified. [Evidence](evidence/enrichment/E9.3-logingov-scheduled-grant.md).
- [x] **E9.3.LG02** — Paired clock checks and live wall-clock expiry passed. The story owner accepted the evidence. [Evidence](evidence/enrichment/E9.3-logingov-clock-separation.md).
- [x] **E9.3.LG03** — Real repeat-login continuity and no terminal revival without approval. Same-account sandbox sign-in preserved the original approved request and revoked grant. The citizen had no Launch action and the prior resource denied access. [signed-in sandbox run](evidence/enrichment/E13.2/pr60-real-signed-in.md).

### E10.1

- [x] **E10.1.AC01** — Anonymous browser/API displays five stable versioned editable bundles. Evidence: [E10.1](evidence/enrichment/E10.1.md), native and Compose synthetic profiles.
- [x] **E10.1.AC02** — Four working simulator contract runs and reviewed bundle-service matrix. Evidence: [E10.1](evidence/enrichment/E10.1.md), native and Compose synthetic profiles.
- [x] **E10.1.AC03** — Owner/purpose/actions/assurance/support/signed metadata contract cases. Evidence: [E10.1](evidence/enrichment/E10.1.md), native and Compose synthetic profiles.
- [x] **E10.1.AC04** — Duplicate/missing owner/reference/cyclic prerequisite/URL/signature/expiry rejection. Evidence: [E10.1](evidence/enrichment/E10.1.md), native and Compose synthetic profiles.
- [x] **E10.1.AC05** — Anonymous discovery zero provider/gateway/agency call assertions. Evidence: [E10.1](evidence/enrichment/E10.1.md), native and Compose synthetic profiles.
- [x] **E10.1.AC06** — Bundle copy/content review; no role/grant/inferred-demographic side effects. Evidence: [E10.1](evidence/enrichment/E10.1.md), native and Compose synthetic profiles.
- [x] **E10.1.AC07** — Populated-state migration and native/Compose no-overwrite/protected-key tests. Evidence: [E10.1](evidence/enrichment/E10.1.md), native and Compose synthetic profiles.
- [x] **E10.1.AC08** — Reviewed bundle-service simulation matrix and no-live-agency boundary. Evidence: [E10.1](evidence/enrichment/E10.1.md), native and Compose synthetic profiles.
- [x] **E10.1.LG01** — Actual signed Login.gov metadata and anonymous provider-independent browsing. Evidence: [signed-out real sandbox run](evidence/enrichment/E13.2/pr60-real-prelogin.md).
- [x] **E10.1.LG02** — The registered Login.gov catalog declares compatibility for every service action. [Catalog evidence](evidence/enrichment/E10.1-logingov-catalog.md).
- [x] **E10.1.LG03** — Public catalog and bundle payload privacy scan; ID.me hold. Evidence: [signed-out real sandbox run](evidence/enrichment/E13.2/pr60-real-prelogin.md).

### E10.2

- [x] **E10.2.AC01** — Per-bundle review/count/edit isolation browser tests. Evidence: [local API/race/React/native browser verification](evidence/enrichment/E10.2.md).
- [x] **E10.2.AC02** — Per-service purpose/status operation/duration/data-boundary review test. Evidence: [local API/race/React/native browser verification](evidence/enrichment/E10.2.md).
- [x] **E10.2.AC03** — Removed/unselected service zero gateway assertion/agency call cases. Evidence: [local API/race/React/native browser verification](evidence/enrichment/E10.2.md).
- [x] **E10.2.AC04** — Separate status consent/request/launch confirmation and fresh decision tests. Evidence: [local API/race/React/native browser verification](evidence/enrichment/E10.2.md).
- [x] **E10.2.AC05** — Per-service generation/cache/in-flight withdrawal race preserving unrelated services. Evidence: [local API/race/React/native browser verification](evidence/enrichment/E10.2.md).
- [x] **E10.2.AC06** — Unknown-outcome same-key and newly confirmed terminal fresh-key tests. Evidence: [local API/race/React/native browser verification](evidence/enrichment/E10.2.md).
- [x] **E10.2.AC07** — Logout/expiry/restart/back-navigation private clearing and fresh reconnection. Evidence: [local API/race/React/native browser verification](evidence/enrichment/E10.2.md).
- [x] **E10.2.AC08** — Overlapping bundle deduplication/ownership/consent duration tests. Evidence: [local API/race/React/native browser verification](evidence/enrichment/E10.2.md).
- [x] **E10.2.LG01** — Real-user five-bundle edit/consent with sanitized service-call counters. Evidence: [signed-in sandbox run](evidence/enrichment/E13.2/pr60-real-signed-in.md).
- [ ] **E10.2.LG02** — Live idle expiry, private API 401 and no old private state on Back or Forward were observed. Repeat sign-in remains open. Second-account verification remains open. [Evidence](evidence/enrichment/nov8-logingov-acceptance.md).
- [ ] **E10.2.LG03** — Two authorized real accounts consent/status/request/grant isolation. Evidence: open; actual Login.gov/human MFA and second authorized account required. Synthetic fixtures do not satisfy this gate.


### E10.3

- [x] **E10.3.AC01** — Citizen/reviewer full state-to-copy interaction matrix. Evidence: verified for the synthetic scope; see [accessibility notes](demo-v2-accessibility.md).
- [x] **E10.3.AC02** — Denial/assurance/unavailable source/freshness/next-action cases. Evidence: verified for the synthetic scope; see [accessibility notes](demo-v2-accessibility.md).
- [x] **E10.3.AC03** — Mobile/list/card/zoom/text-resize primary-action and overflow checks. Evidence: verified for the synthetic scope; see [accessibility notes](demo-v2-accessibility.md).
- [x] **E10.3.AC04** — Keyboard/focus/modal/error/async announcement/expiry tests. Evidence: verified for the synthetic scope, including successive decision and local expiry announcements; see [accessibility notes](demo-v2-accessibility.md).
- [ ] **E10.3.AC05** — Desktop and mobile keyboard and axe passed, including Login.gov recovery. Independent screen-reader record remains open. [Evidence](demo-v2-accessibility.md).
- [x] **E10.3.AC06** — Expiry/withdrawal/back-navigation/late-update privacy recovery tests. Evidence: verified for the synthetic scope, including idle data clearing without a request, tab refocus and a late response after session replacement; see [accessibility notes](demo-v2-accessibility.md).
- [x] **E10.3.AC07** — Reviewer forms and agency response page accessibility interaction matrix. Evidence: verified for the synthetic scope; see [accessibility notes](demo-v2-accessibility.md).
- [x] **E10.3.AC08** — Plain-language simulation/eligibility content review across five bundles. Evidence: verified for the synthetic scope; see [accessibility notes](demo-v2-accessibility.md).
- [ ] **E10.3.LG01** — Registered recovery and return focus are recorded and the walkthrough has defined observations. Independent screen-reader execution remains open. [Evidence](demo-v2-accessibility.md).
- [x] **E10.3.LG02** — Registered redirect, cancellation, and callback failure returned safe focus and recovery text. The authenticated return focused My Services. [Evidence](evidence/enrichment/E10.3-logingov-recovery.md).
- [ ] **E10.3.LG03** — Live idle expiry, private API 401 and no old private state on Back or Forward were observed. Repeat sign-in remains open. Second-account verification remains open. [Evidence](evidence/enrichment/nov8-logingov-acceptance.md).

### E11.1

- [x] **E11.1.AC01** — Versioned real/fixture/held-ID.me provider capability matrix review. Evidence: [local E11.1 evidence](evidence/enrichment/E11.1.md).
- [x] **E11.1.AC02** — Signed per-action CSP/assurance/freshness/verification schema and unknown-value tests. Evidence: [local E11.1 evidence](evidence/enrichment/E11.1.md).
- [x] **E11.1.AC03** — Evidence provenance/mapping/authentication-time validation matrix. Evidence: [local E11.1 evidence](evidence/enrichment/E11.1.md).
- [x] **E11.1.AC04** — Requested-only/MFA/login-success cannot create verified proof test. Evidence: [local E11.1 evidence](evidence/enrichment/E11.1.md).
- [x] **E11.1.AC05** — Finite sanitized requirements/next-step schema and invalid-policy denial. Evidence: [local E11.1 evidence](evidence/enrichment/E11.1.md).
- [x] **E11.1.AC06** — Encrypted assertion/pairwise identity and public-hint privacy tests. Evidence: [local E11.1 evidence](evidence/enrichment/E11.1.md).
- [x] **E11.1.AC07** — Basic action and ID.me offline regression plus generation drift checks. Evidence: [local E11.1 evidence](evidence/enrichment/E11.1.md).
- [x] **E11.1.AC08** — Official-doc/registered-profile capability gap review. Evidence: [local E11.1 evidence](evidence/enrichment/E11.1.md).
- [x] **E11.1.LG01** — Approved actual profile and sanitized observed claim-presence record. Evidence: [human sandbox callback](evidence/enrichment/E11.1-logingov-claim-presence.md).
- [x] **E11.1.LG02** — A basic launch succeeded and the two incompatible agency policies returned typed denials. [Evidence](evidence/enrichment/E11.1-logingov-policy-outcomes.md).
- [x] **E11.1.LG03** — Evidence provenance review: fixture/unapproved proofing does not close live gate. Evidence: [documentary scope](evidence/enrichment/E11.1.md).

### E11.2

- [x] **E11.2.AC01** — Continuation browser/context/agency/service/action/consent/intent binding matrix. Evidence: [local E11.2 evidence](evidence/enrichment/E11.2.md).
- [x] **E11.2.AC02** — Single-use TTL/capacity test; opaque-URL/storage privacy scan. Evidence: [local E11.2 evidence](evidence/enrichment/E11.2.md).
- [x] **E11.2.AC03** — Capability gate blocks unsupported real-profile redirect/parameter changes. Evidence: [local E11.2 evidence](evidence/enrichment/E11.2.md).
- [x] **E11.2.AC04** — Validated evidence then fresh agency decision; no auto-mutation test. Evidence: [local E11.2 evidence](evidence/enrichment/E11.2.md).
- [x] **E11.2.AC05** — Original scoped key and reconfirmation duplicate-return cases. Evidence: [local E11.2 evidence](evidence/enrichment/E11.2.md).
- [x] **E11.2.AC06** — Cross-browser/account/action/expiry/logout/withdrawal/restart/replay matrix. Evidence: [local E11.2 evidence](evidence/enrichment/E11.2.md).
- [x] **E11.2.AC07** — Cancel/provider-error/network-interruption recovery; preserve revocation retry handle. Evidence: [local E11.2 evidence](evidence/enrichment/E11.2.md).
- [x] **E11.2.AC08** — Provider auth/issuer/nonce/private-key-JWT/PKCE-profile regression cases. Evidence: [local E11.2 evidence](evidence/enrichment/E11.2.md).
- [x] **E11.2.LG01** — The registered auth-only profile redirected, cancelled and returned after human MFA. A permitted basic action launched; stronger requirements did not resume or launch. [Evidence](evidence/enrichment/E11.2-logingov-unsupported-continuation.md).
- [x] **E11.2.LG02** — The actual auth-only continuation returned an explicit blocked result without a protected launch or provider request. [Evidence](evidence/enrichment/E11.2-logingov-unsupported-continuation.md).
- [ ] **E11.2.LG03** — Real repeat-login/different-account/replay continuation isolation and pairwise continuity. Evidence: pending.

### E11.3

- [x] **E11.3.AC01** — Sufficient/unknown/insufficient/stale/step-up/cancel/error fixture scenario matrix. Evidence: [local fixture report](evidence/enrichment/E11.3.md).
- [x] **E11.3.AC02** — Separate fixture issuer/config/UI/report labels and real-profile rejection. Evidence: [local fixture report](evidence/enrichment/E11.3.md).
- [x] **E11.3.AC03** — Per-action synthetic stronger-policy evidence/privacy tests. Evidence: [local fixture report](evidence/enrichment/E11.3.md).
- [x] **E11.3.AC04** — Grant x evidence table proves auth cannot activate denied/pending/revoked grant. Evidence: [local fixture report](evidence/enrichment/E11.3.md).
- [x] **E11.3.AC05** — Fixture evidence/freshness controls preserve cryptographic/security time. Evidence: [local fixture report](evidence/enrichment/E11.3.md).
- [x] **E11.3.AC06** — Every fixture toggle rejected in real-provider and staging config/API tests. Evidence: [local fixture report](evidence/enrichment/E11.3.md).
- [x] **E11.3.AC07** — Continuation browser/user/action/TTL/consume/consent abuse matrix. Evidence: [local fixture report](evidence/enrichment/E11.3.md).
- [x] **E11.3.AC08** — Reviewed side-by-side real-basic/fixture-strong/future-capability report. Evidence: [local fixture report](evidence/enrichment/E11.3.md).
- [x] **E11.3.LG01** — The live auth-only browser and real launcher rejected forged evidence and fixture access. [Evidence](evidence/enrichment/E11.3-logingov-forged-upgrade.md).
- [x] **E11.3.LG02** — One live auth-only session used a separately granted basic service and was denied a stronger-only action. [Evidence](evidence/enrichment/E11.3-logingov-basic-versus-strong.md).
- [x] **E11.3.LG03** — Separate live/fixture reports and no live ID.me/CLEAR/linking traffic. Evidence: [local fixture report](evidence/enrichment/E11.3.md).

### E12.1

- [x] **E12.1.AC01** — Versioned custom lifecycle-event schema and CAEP boundary review. Evidence: [E12.1](evidence/enrichment/E12.1.md); local synthetic/API/PostgreSQL/mTLS proof. Subsequent delivery/cache processing is documented in [E12.2](evidence/enrichment/E12.2.md).
- [x] **E12.1.AC02** — Event field/minimization/version/TTL/subscription-binding tests. Evidence: [E12.1](evidence/enrichment/E12.1.md); local synthetic/API/PostgreSQL/mTLS proof. Subsequent delivery/cache processing is documented in [E12.2](evidence/enrichment/E12.2.md).
- [x] **E12.1.AC03** — Consent-only creation and independent agency-scoped opaque handle tests. Evidence: [E12.1](evidence/enrichment/E12.1.md); local synthetic/API/PostgreSQL/mTLS proof. Subsequent delivery/cache processing is documented in [E12.2](evidence/enrichment/E12.2.md).
- [x] **E12.1.AC04** — Business/audit/outbox rollback and unique logical event retry tests. Evidence: [E12.1](evidence/enrichment/E12.1.md); local synthetic/API/PostgreSQL/mTLS proof. Subsequent delivery/cache processing is documented in [E12.2](evidence/enrichment/E12.2.md).
- [x] **E12.1.AC05** — Pinned signature/algorithm/audience/caller/mTLS/validity/size rejection. Evidence: [E12.1](evidence/enrichment/E12.1.md); local synthetic/API/PostgreSQL/mTLS proof. Subsequent delivery/cache processing is documented in [E12.2](evidence/enrichment/E12.2.md).
- [x] **E12.1.AC06** — Concurrent 10000-record admission rollback and expiry/dead-letter bound tests. Evidence: [E12.1](evidence/enrichment/E12.1.md); local synthetic/API/PostgreSQL/mTLS proof. Subsequent delivery/cache processing is documented in [E12.2](evidence/enrichment/E12.2.md).
- [x] **E12.1.AC07** — Agency-only persisted subscriptions/outbox and bounded transient CAX routing privacy scan. Evidence: [E12.1](evidence/enrichment/E12.1.md); local synthetic/API/PostgreSQL/mTLS proof. Subsequent delivery/cache processing is documented in [E12.2](evidence/enrichment/E12.2.md).
- [x] **E12.1.AC08** — Subscribe/unsubscribe/ordering/idempotency/expiry contract tests. Evidence: [E12.1](evidence/enrichment/E12.1.md); local synthetic/API/PostgreSQL/mTLS proof. Subsequent delivery/cache processing is documented in [E12.2](evidence/enrichment/E12.2.md).
- [x] **E12.1.LG01** — The live citizen created distinct subscriptions in two agencies after explicit consent. [Evidence](evidence/enrichment/E12.1-logingov-subscription-scope.md).
- [x] **E12.1.LG02** — Live withdrawal, logout, idle expiry and delivery-handle replay denial passed. [Evidence](evidence/enrichment/E12.1-logingov-subscription-retirement.md).
- [x] **E12.1.LG03** — The live outbox and application logs passed the scoped privacy scan. [Evidence](evidence/enrichment/E12.1-logingov-event-privacy.md).

### E12.2

- [x] **E12.2.AC01** — Injected-clock worker/deadline/exponential backoff/jitter/expiry/dead-letter tests. Evidence: [E12.2](evidence/enrichment/E12.2.md); local synthetic/API/PostgreSQL/mTLS/race/browser scope, 2026-11-01.
- [x] **E12.2.AC02** — Outbox/dedup/worker saturation and idle-no-busy-loop checks. Evidence: [E12.2](evidence/enrichment/E12.2.md); local synthetic/API/PostgreSQL/mTLS/race/browser scope, 2026-11-01.
- [x] **E12.2.AC03** — Matching service/generation/version invalidation plus next-interaction fresh decision. Evidence: [E12.2](evidence/enrichment/E12.2.md); local synthetic/API/PostgreSQL/mTLS/race/browser scope, 2026-11-01.
- [x] **E12.2.AC04** — Forged event cannot set status/grant/authorization test. Evidence: [E12.2](evidence/enrichment/E12.2.md); local synthetic/API/PostgreSQL/mTLS/race/browser scope, 2026-11-01.
- [x] **E12.2.AC05** — Duplicate/reordered/older event monotonicity and safe acknowledgment tests. Evidence: [E12.2](evidence/enrichment/E12.2.md); local synthetic/API/PostgreSQL/mTLS/race/browser scope, 2026-11-01.
- [x] **E12.2.AC06** — Logout/withdrawal/restart old-generation and in-flight-result race cases. Evidence: [E12.2](evidence/enrichment/E12.2.md); local synthetic/API/PostgreSQL/mTLS/race/browser scope, 2026-11-01.
- [x] **E12.2.AC07** — Deadline/circuit-breaker/4-call/cache fallback regression cases. Evidence: [E12.2](evidence/enrichment/E12.2.md); local synthetic/API/PostgreSQL/mTLS/race/browser scope, 2026-11-01.
- [x] **E12.2.AC08** — Metrics canaries, citizen idle-clock invariant and no polling call counts. Evidence: [E12.2](evidence/enrichment/E12.2.md); local synthetic/API/PostgreSQL/mTLS/race/browser scope, 2026-11-01.
- [x] **E12.2.LG01** — Real reviewer approval/revocation then next-interaction current service status. Evidence: [signed-in sandbox run](evidence/enrichment/E13.2/pr60-real-signed-in.md).
- [ ] **E12.2.LG02** — Fixture logout purged the queue. Signed late delivery did not affect the new session. Registered and different-account checks remain open. [Evidence](evidence/enrichment/E12.2-logingov-late-delivery.md).
- [x] **E12.2.LG03** — Document and demonstrate local revocation only, no upstream/global logout claim. Evidence: [local semantics and partition bounds](event-delivery.md); documentary-only criterion, no actual-provider claim.

### E12.3

- [x] **E12.3.AC01** — Versioned drop/delay/duplicate/reorder/corrupt/scope/expiry/capacity adversarial scenarios. Evidence: [scoped native/race/measurement proof](evidence/enrichment/E12.3.md).
- [x] **E12.3.AC02** — Lost-event cached-active and already-open-resource expiry/revocation denial. Evidence: [scoped native/race/measurement proof](evidence/enrichment/E12.3.md).
- [x] **E12.3.AC03** — One-agency outage preserves healthy agency and indeterminate-not-denied status. Evidence: [scoped native/race/measurement proof](evidence/enrichment/E12.3.md).
- [x] **E12.3.AC04** — Portal/gateway/agency restart and introspection partition revocation-bound cases. Evidence: [scoped native/race/measurement proof](evidence/enrichment/E12.3.md).
- [x] **E12.3.AC05** — Bounded reconnect/drain/stale discard/no event storm/no idle extension tests. Evidence: [scoped native/race/measurement proof](evidence/enrichment/E12.3.md).
- [x] **E12.3.AC06** — Canary scan of application/browser/test/common logs and actual ingress if provided. Evidence: [scoped native/race/measurement proof](evidence/enrichment/E12.3.md).
- [x] **E12.3.AC07** — Fixed fixture workload reports lag/recovery/CPU/RSS/depth/calls and boundaries. Evidence: [scoped native/race/measurement proof](evidence/enrichment/E12.3.md).
- [x] **E12.3.AC08** — Local-only fault gating; provider crypto/TLS/policy remains intact. Evidence: [scoped native/race/measurement proof](evidence/enrichment/E12.3.md).
- [x] **E12.3.LG01** — The live citizen observed an isolated retirement outage, recovered access and was denied after revocation. [Evidence](evidence/enrichment/E12.3-logingov-agency-outage.md).
- [ ] **E12.3.LG02** — Fixture and receiver tests verify old event replay cannot invalidate or suppress current status. Registered and second-account scope remains open. [Evidence](evidence/enrichment/E12.3.md).
- [x] **E12.3.LG03** — Real-versus-fixture report labeling and no shared-provider load/fault test. Evidence: [scoped native/race/measurement proof](evidence/enrichment/E12.3.md).

### E13.1

- [x] **E13.1.AC01** — Language-neutral schema and Go adapter executable operation coverage. Evidence: [E13.1](evidence/enrichment/E13.1.md); scope is automated/documentary/offline only.
- [x] **E13.1.AC02** — Required/optional/unknown capability version-negotiation conformance. Evidence: [E13.1](evidence/enrichment/E13.1.md); scope is automated/documentary/offline only.
- [x] **E13.1.AC03** — Independent agency identity/key/data and intended assertion audience/action/caller/replay cases. Evidence: [E13.1](evidence/enrichment/E13.1.md); scope is automated/documentary/offline only.
- [x] **E13.1.AC04** — Ownership/idempotency/race/expiry/revocation/assurance/minimal-response conformance. Evidence: [E13.1](evidence/enrichment/E13.1.md); scope is automated/documentary/offline only.
- [x] **E13.1.AC05** — Malformed/oversize/unknown/key-rollover/cert/URL/timeout/withdrawal conformance negatives. Evidence: [E13.1](evidence/enrichment/E13.1.md); scope is automated/documentary/offline only.
- [x] **E13.1.AC06** — Per-test generated keys/synthetic IDs; external-provider network-denial test. Evidence: [E13.1](evidence/enrichment/E13.1.md); scope is automated/documentary/offline only.
- [x] **E13.1.AC07** — Same executable suite passes reference plus all four service profiles. Evidence: [E13.1](evidence/enrichment/E13.1.md); scope is automated/documentary/offline only.
- [x] **E13.1.AC08** — Enrollment/account-continuity docs review; no email or cross-provider matching. Evidence: [E13.1](evidence/enrichment/E13.1.md); scope is automated/documentary/offline only.
- [x] **E13.1.LG01** — Adapter assertion-versus-upstream-ID-token docs and policy conformance. Evidence: [E13.1](evidence/enrichment/E13.1.md); scope is automated/documentary/offline only.
- [x] **E13.1.LG02** — Offline Login.gov-profile conformance plus ID.me compatibility regressions. Evidence: [E13.1](evidence/enrichment/E13.1.md); scope is automated/documentary/offline only.
- [x] **E13.1.LG03** — Human real-user request on conformant basic-policy agency and continuity evidence. Human auth-only sandbox sign-in and approval used the conformant synthetic agency. A count-only agency query verified the same account and earlier approval history after a fresh sign-in. [signed-in sandbox run](evidence/enrichment/E13.2/pr60-real-signed-in.md).

### E13.2

- [x] **E13.2.AC01** — Named versioned full scenario inventory and reproducible runner reports. Evidence: [local scenario verification](evidence/enrichment/E13.2.md).
- [x] **E13.2.AC02** — Local marker/operator gate; staging/citizen route rejection. Evidence: [local scenario verification](evidence/enrichment/E13.2.md).
- [x] **E13.2.AC03** — Real mode allows explicit agency-only actions but rejects fixture identity/evidence/time. Evidence: [local scenario verification](evidence/enrichment/E13.2.md).
- [x] **E13.2.AC04** — Business/security/fixture clock separation and immutable trust tests. Evidence: [local scenario verification](evidence/enrichment/E13.2.md).
- [x] **E13.2.AC05** — Per-run private keys/origins/credentials and role-environment leak tests. Evidence: [local scenario verification](evidence/enrichment/E13.2.md).
- [x] **E13.2.AC06** — Fixture seeding isolated; real grant comes from owned request and reviewer approval. Evidence: [local scenario verification](evidence/enrichment/E13.2.md).
- [x] **E13.2.AC07** — Dry-run/reset ownership/path/running-project/unrelated-volume sentinel tests. Evidence: [local scenario verification](evidence/enrichment/E13.2.md).
- [x] **E13.2.AC08** — Sanitized inspect/status plus no-overwrite/owned-process stop checks. Evidence: [local scenario verification](evidence/enrichment/E13.2.md).
- [x] **E13.2.AC09** — Unattended fixture versus human-assisted live run with separate evidence. Evidence: [signed-in sandbox run](evidence/enrichment/E13.2/pr60-real-signed-in.md).
- [x] **E13.2.LG01** — The registered profile rejected fixture controls and a fresh Login.gov callback succeeded during a simulated agency delivery hold. [Evidence](evidence/enrichment/E13.2/nov7-agency-delivery-hold.md).
- [x] **E13.2.LG02** — Human MFA/no provider account manipulation/no secret artifacts. Evidence: [signed-in sandbox run](evidence/enrichment/E13.2/pr60-real-signed-in.md).
- [ ] **E13.2.LG03** — Real relogin/second-account isolation after only permitted owned-agency reset. Evidence: pending.

### E13.3

- [x] **E13.3.AC01** — Single full-journey script case inventory and local native execution; Compose is separately scoped. Evidence: [E13.3](evidence/enrichment/E13.3.md).
- [x] **E13.3.AC02** — 169-criterion and applicable baseline-gate evidence mapping. Evidence: [matrix and scoped review](evidence/enrichment/E13.3.md); original external gates remain open.
- [x] **E13.3.AC03** — Full-source Go coverage plus separate citizen/reviewer four-metric gates. Evidence: [E13.3](evidence/enrichment/E13.3.md).
- [x] **E13.3.AC04** — Race/API/conformance/typecheck/build/drift/security/browser and actual hosted CI evidence. Both hosted workflows and the registry-backed standard Compose scenario passed on 879eb87. The subsequent evidence-only PR workflow passed and its separate push retry is tracked independently. [hosted and Compose results](evidence/enrichment/E13.3.md).
- [ ] **E13.3.AC05** — Desktop/mobile keyboard and axe, native agency response and reviewer checks passed. Independent screen-reader execution remains open. [Evidence](evidence/enrichment/E13.3-nov8-accessibility.md).
- [x] **E13.3.AC06** — Local privacy and bounded-retention checks; actual ingress/telemetry remains an open private-environment gate. Evidence: [scoped local verification](evidence/enrichment/E13.3.md).
- [x] **E13.3.AC07** — 10-minute 20rps/200-session fixture report across expanded services and event activity. Evidence: [measured local fixture](evidence/enrichment/E13.3.md).
- [x] **E13.3.AC08** — Sampled RSS, assets and warm-p95 budgets; reviewer assets reported separately. Evidence: [measured local fixture](evidence/enrichment/E13.3.md).
- [ ] **E13.3.AC09** — Clean-clone fixture walkthrough and recovery rehearsal passed. Independent engineer execution remains open. [Evidence](demo-v2-scenarios.md).
- [x] **E13.3.AC10** — Release-scope/ID.me-hold/private-hosting/production limitation review. Evidence: [documentary scope](evidence/enrichment/E13.3.md).
- [ ] **E13.3.LG01** — Human actual MFA/relogin/second-account/approval/launch/revoke/logout journey. Human sign-in, same-account continuity, simulated approval, launch, revocation and local logout verified. Second-account isolation remains open. [signed-in sandbox run](evidence/enrichment/E13.2/pr60-real-signed-in.md).
- [ ] **E13.3.LG02** — Actual registered Login.gov client-certificate overlap/retirement continuity. Evidence: pending.
- [x] **E13.3.LG03** — Opt-in human live scripts; fixture-only load/fault and sanitized candidate artifacts. Evidence: [documentary and local control scope](evidence/enrichment/E13.3.md).
- [x] **E13.3.LG04** — Baseline scoped-gate accounting preserves held mixed-provider issues. Evidence: [documentary scope](evidence/enrichment/E13.3.md).

## Evidence handling

Records identify commit, date, environment, provider profile and automated/manual scope. Do not publish credentials, subjects, tokens, raw request/consent bodies or evidence documents. Live Login.gov MFA/two-account/client-certificate, manual screen-reader, hosted verification, private ingress/deployment and independent handoff checks stay open until performed. Held ID.me criteria remain unchanged.
