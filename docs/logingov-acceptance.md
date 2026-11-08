# Login.gov implementation and acceptance ledger

This page and its 28-story table describe the historical MVP Login.gov
increment, including the historical 218/245 baseline count. The current 15
E9–E13 stories are tracked in the [enrichment acceptance ledger](enrichment-acceptance.md),
[169-criterion matrix](evidence/enrichment/criterion-matrix.csv), and
[integrated E13.3 evidence](evidence/enrichment/E13.3.md). Do not combine these
unreconciled counts. The current ledger records repeat-login continuity for one
account. Certificate rotation and independent human review remain open. The
owner deferred second-account checks and deployment validation because a
second authorized account and staging or production targets are unavailable.
ID.me live work remains on hold.

This increment adds configurable Login.gov sandbox basic sign-in to PR #38.
All 28 versioned stories now include explicit Login.gov acceptance criteria,
and their GitHub issues share the same checklists. Pending ID.me requirements
remain open and its live work stays on hold. The [expanded ledger](acceptance.md)
records 218/245 verified criteria; 180/201 was the historical pre-Login.gov count.
A provider mock never substitutes for actual provider evidence.

Live pre-login update: four real-sandbox browser checks now pass, including the
registered application page and provider cancellation. Certificate/key matching
is verified locally, and a human-assisted real sandbox login/MFA returned to
CAX successfully. Consent, both agency status checks, simulated request/cancel
and logout passed. The [later signed-in run](evidence/enrichment/E13.2/pr60-real-signed-in.md)
verified repeat-login continuity and the protected-action journey with that
same account. Second-account ownership remains a separate open gate.

## Login.gov increment checklist

- [x] Independent Login.gov adapter using OIDC Authorization Code and RS256 `private_key_jwt` client authentication.
- [x] Configurable client ID, sandbox issuer, registered callback, scope, ACR values, public certificate and gateway private-key file; signed certificate/key matching, expiry and secure key validation.
- [x] Legacy ID.me adapter/manifest compatibility and separate provider callback/subject namespaces.
- [x] Validated provider signatures/JWKS, issuer, audience/authorized party, nonce, time constraints and supplied code/access-token hashes.
- [x] Bounded upstream HTTP, sanitized errors, no browser/provider tokens, no UserInfo/profile attributes and no invented assurance/freshness.
- [x] Local public-key-only mock validates signed client assertions, replay/expiry and single-use codes; two synthetic people support ownership checks.
- [x] Gateway/CAX/agency startup, provider-specific sign-in UI, local operator behavior and native/Compose launcher support.
- [x] Unit/API tests and desktop/mobile browser tests; complete Login.gov-profile and legacy ID.me-profile native stack journeys.
- [x] Coverage gates >=85% and generated contracts, build and source-security verification.
- [x] Setup, parameter reference, real sandbox walkthrough and rotation/rollback runbook.
- [x] Real Login.gov sandbox sign-in and token redemption with the registered application and human-operated MFA.
- [x] Actual provider cancellation, consent, agency status, simulated request/cancel and local logout.
- [ ] Real-provider repeat-login continuity and second-account isolation. One-account continuity passed. Second-account isolation is deferred.
- [ ] Actual Partner Portal client-certificate overlap/retirement exercise and sanitized live evidence. [Offline preparation](logingov-sandbox.md#rotation-failure-and-rollback) has a tested command to reissue the local manifest without changing the active profile.
- [ ] Human screen-reader review, controlled private staging and independent human handoff. Deployment validation is deferred.
- [x] Hosted GitHub Actions verification passed for the local provider profiles. See the [E1.3 record](stories/E1.3.md#implementation-evidence) and [PR #62 checks on `c38b04a`](https://github.com/tauliang/cax/pull/62/commits/c38b04a1788647e1b1e339435a1a92c8b38a51dd).

## Story requirements and provider evidence

"Local" below means implemented/tested code or runbook, not completed live
provider/deployment acceptance. The exact expanded criteria are in docs/stories and the linked GitHub issues.

| Story | Login.gov implementation/test evidence | Remaining provider or inherited gate |
|---|---|---|
| E1.1 | `internal/logingov`, signed `upstream` configuration, sandbox runbook | Real basic login/configuration verified; repeat-login/second account remains open |
| E1.2 | OpenAPI public provider field; generated Go/TypeScript; existing federation contracts | None local |
| E1.3 | Provider-selecting commands/native/Compose launchers; hosted workflow passed for both local provider profiles | None for this criterion |
| E2.1 | Gateway callback/browser binding; JWT token exchange; local mock real HTTP flow | Basic real round trip/MFA verified; complete provider scenarios remain under E7.3 |
| E2.2 | `internal/logingov/client_test.go`: signatures, claims, hashes, rollover, malformed/oversized responses | Confirm actual returned profile in live sandbox; stronger assurance out of scope |
| E2.3 | Configured CSP in subject derivation and encrypted assertions; agency pins selected CSP | No implicit cross-provider grant migration |
| E2.4 | Existing expiry/logout/race tests plus Login.gov full-stack logout/relogin | Global provider logout not claimed |
| E3.1 | Signed provider configuration; public catalog names Login.gov without claims | None local |
| E3.2 | Existing explicit consent and confirmation tests, Login.gov full-stack connection | Human screen-reader consent review |
| E3.3 | Existing withdrawal/in-flight/expiry tests remain passing | None local |
| E3.4 | Existing recommendation editing and browser tests remain passing | None local |
| E4.1 | Separate processes/keys/DBs in both launchers; Login.gov mock fixture enrollment | Private staging evidence |
| E4.2 | Agency provider-pinning API test and existing current-policy/unknown-assurance tests | No policy downgrades for basic sign-in |
| E4.3 | Login.gov full-stack two-user ownership, cancellation and pending-request rediscovery | None local |
| E4.4 | Login.gov full-stack operator approval, revocation and protected-action denial | None local |
| E5.1 | Gateway issues scoped envelopes for Login.gov; existing signed-response/consent tests | None local |
| E5.2 | Existing idempotency/timeout/race tests; Login.gov request journey | None local |
| E5.3 | Existing bounded/coalesced/cache/circuit tests remain passing | None local |
| E6.1 | Provider-specific public label; React coverage and desktop/mobile fixtures | None local |
| E6.2 | Login.gov full-stack browser-bound launches and cached-active revocation | None local |
| E6.3 | Login.gov full-stack request rediscovery/approval/cancel; existing recovery tests | None local |
| E6.4 | Desktop/mobile axe/keyboard and shared-device checks; Login.gov logout | Human screen-reader walkthrough |
| E7.1 | Provider callback mix-up/CSP pinning, invalid JWTs, HTTP bounds and signing-key rollover tests | Real client-certificate rollover, deployed rotation exercise |
| E7.2 | Gateway-only key injection, minimized identity result and existing leak/retention tests | Deployed canary/telemetry inspection |
| E7.3 | Native Login.gov mock and unchanged legacy provider acceptance journeys | Real Login.gov acceptance is not replaced by the mock |
| E8.1 | Configurable native/Compose startup, sandbox-only validation, key separation and rollback runbook | Participant-limited private staging/rollback |
| E8.2 | [Login.gov profile fixture workload](evidence/enrichment/E13.3/pr60-workload-92e1d95.json); asset build; no added background polling | Scheduled staging shutdown |
| E8.3 | Fresh setup/configuration/rotation/rollback/verification runbook and this ledger | Independent human handoff and remaining external release gates |

The ID.me hold is honored: no live ID.me work or attempt to satisfy its external
acceptance was performed. Shared gateway plumbing is generalized with regression
tests; the ID.me protocol implementation is preserved through an identity type
alias. Runtime selection is deployment-owned, with no browser account linking.

See [sandbox setup](logingov-sandbox.md) and [verification](verification.md).
