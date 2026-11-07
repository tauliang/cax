# PR #60 acceptance closure implementation plan

> **For agentic workers:** Use `superpowers:executing-plans` to complete the checklist. Start each defect fix with a failing regression.

**Goal:** Resolve the two reviewer regressions and collect the evidence needed to close the remaining acceptance criteria for PR #60.

**Architecture:** Keep session authority at the agency reviewer API. The reviewer UI uses the API's deadline to clear private state and accepts queue results only for its current request. Verify the resulting release candidate through the existing fixture suites, then use the registered Login.gov sandbox and an authorized private staging environment for their respective checks.

**Tech stack:** Go, OpenAPI, React/TypeScript, Vitest, Playwright, PostgreSQL, Docker Compose and GitHub Actions.

**Spec:** [Roadmap #39](https://github.com/tauliang/cax/issues/39), [story criteria](2026-10-31-demo-v2-requirements.csv), [acceptance ledger](../../enrichment-acceptance.md) and [integrated story #59](https://github.com/tauliang/cax/issues/59).

The reviewed head is `9ca7145f0370c0401b44e3a4144f235b267eddac`. Its [PR verification run](https://github.com/tauliang/cax/actions/runs/41563425648) passed. The ledger records 126 verified, three partial and 40 open criteria. Reopen E9.1.AC06 for the reviewer UI and E10.3.AC04/AC06 for the expiry findings until the regressions pass. Recompute the recorded counts when updating the ledger.

Start Tasks 1 and 2 while preparing the build environment for Task 3. Arrange a second account, a Partner Portal administrator, independent reviewers and private staging in parallel. The one-account walkthrough can begin as soon as the reviewer fixes pass fixture verification.

The follow-up fixes and scoped results are in the [acceptance ledger](../../enrichment-acceptance.md). The standard Compose exercise passed. The subsequent hosted cookie-fixture failure passed after a local fixture correction; full hosted verification remains open. The [one-account signed-in walkthrough](../../evidence/enrichment/E13.2/pr60-real-signed-in.md) records human sign-in, five-bundle consent, the isolated reviewer queue, launch and revocation, denial and cancellation, and local sign-out. Repeat login, a second account, registered certificate retirement, independent accessibility and setup, and deployed staging remain open.

## Global constraints

- Preserve the reviewer API's 15-minute idle and 60-minute absolute expiry, cookie scope, CSRF and origin checks. Keep private reviewer data at the owning agency.
- Keep Go statement coverage at or above 85%. Keep statements, branches, functions and lines at or above 85% in each frontend. Use the existing generated contract, security and browser checks.
- Use human MFA with the registered Login.gov auth-only profile. Keep the client private key at the gateway. Use fixtures and synthetic agencies for load, fault injection and unattended tests. Live ID.me work stays on hold.
- Record the tested SHA, environment, provider profile, date, case IDs, outcomes and evidence link. Publish sanitized results only. Keep provider subjects, credentials, request bodies and private logs in the approved evidence boundary.
- Follow-up commits belong on the PR branch after implementation is authorized. Keep story and criterion IDs in each commit's evidence.

## Review focus

- Reverse-order queue responses and a decision refresh after a filter change belong in Task 1.
- An idle or backgrounded reviewer tab, activity near the absolute cap and stale responses after session replacement belong in Task 2.
- A clean build with all pinned image sources available and no local artifacts belongs in Task 3.
- A second real account interacting with stale request, consent, continuation and event state belongs in Task 5.
- A rollback against an already migrated database belongs in Task 8.

## Task 1. Keep the reviewer queue tied to its current filter

**Owner:** Reviewer frontend engineer. **Criteria:** E9.1.AC06.

**Files:** `agency-web/src/App.tsx`, `agency-web/src/App.test.tsx`.

- [x] Add a deferred-response test: select Pending, switch to Denied, let Denied render, then release Pending. Assert the Denied filter, its rows and its cursor stay together. Add a case where a decision completes after the filter changes and refreshes the current filter.
- [x] Run `npm --prefix agency-web test -- src/App.test.tsx`. Confirm the new tests reproduce the stale rows or refresh on the reviewed code.
- [x] Give queue loads a request sequence in addition to their session generation. Apply rows, cursor and retry state only to the current load. Invalidate pending loads on session clear and keep pagination tied to the filter that produced its cursor. Resolve decision refreshes against the current filter.
- [x] Rerun the reviewer tests and build. Confirm the existing sign-in, logout, pagination and decision paths pass. Commit the E9.1 fix with the regression result.

## Task 2. Clear reviewer data at session expiry

**Owner:** Agency API and reviewer frontend engineer. **Criteria:** E9.1.AC05, E10.3.AC04 and E10.3.AC06.

**Files:** `internal/agencyhttp/reviewer.go`, `internal/agencyhttp/reviewer_test.go`, `api/reviewer.yaml`, generated reviewer contracts, `agency-web/src/App.tsx`, `agency-web/src/Grants.tsx` and their tests.

- [x] Add a fake-clock UI test that leaves a loaded queue idle past 15 minutes, without triggering a follow-up request. Assert the queue and detail clear, an accessible expiry message appears and sign-in is offered. Cover refocus after backgrounding, a stale response after a replacement session and activity near the 60-minute cap.
- [x] Add API tests with the injected server clock. Verify the advertised remaining lifetime after login and accepted activity, the absolute cap and the existing rejection of expired or mismatched sessions. Run `go test -race ./internal/agencyhttp -run 'TestReviewer'` and the reviewer Vitest suite to establish the baseline.
- [x] Advertise the server-calculated remaining lifetime in a documented `X-CAX-Reviewer-Session-TTL-Ms` response header. Compute it from the earlier of the idle and absolute deadlines when an authenticated request is accepted. Keep response bodies compatible. Consume the header through the reviewer request path used by sign-in, bootstrap, queue, detail, decisions and grants. Anchor the deadline to request start so response delay does not extend it. Require a valid deadline before displaying private data. Discard lifetime updates from older requests or replaced sessions and preserve the existing expiry handling on `401`.
- [x] Clear queue, grant, detail and pending action state at the deadline through the existing session reset path. Recheck the deadline on focus and visibility return. Use a local timer so expiry handling does not generate activity that keeps the server session alive.
- [x] Run `make generate`, the API and reviewer tests, `npm --prefix agency-web run build` and the reviewer and cross-tab fixture browser groups. Confirm no private rows or retry action reappear after expiry or session replacement. Commit the E10.3 fix with evidence.

## Task 3. Verify standard images and reconcile hosted evidence

**Owner:** Build or release engineer. **Criteria:** E13.3.AC03, E13.3.AC04 and baseline #12.AC04.

**Files:** `deploy/Dockerfile`, `deploy/compose.local.yaml`, `.github/workflows/verify.yml`, [acceptance ledger](../../enrichment-acceptance.md), the [source matrix](2026-10-31-demo-v2-requirements.csv) and its structured result contexts and generated outputs.

- [x] Link the successful run on `9ca7145` in the current ledger and result contexts. Keep earlier timeouts in their dated records. Regenerate the matrix with `python3 scripts/criteria-matrix.py --write` and verify with the same command without `--write`.
- [x] On a clean checkout with Docker and registry access, verify resolution of the pinned base images. Run the [Compose scenario](../../demo-v2-scenarios.md#unattended-fixture-exercise) in a fresh owned project with the standard build path selected. Build and start CAX, gateway, fixture provider and the four agency services using the registry-backed Dockerfile. Verify the packaged reviewer UI loads. Record source SHA, image IDs and base digests. Verify readiness and the full Compose scenario. Include the operator image if the walkthrough requires it.
- [ ] If the build fails, retain the first failing stage and its sanitized output. Fix the source or pinned build input if needed, then rerun the standard path. Record the result separately from the existing fixture-artifact Compose run.
- [ ] Run the full PR workflow on the resulting candidate. Confirm all coverage floors and the owned PostgreSQL, browser, contract, build and security checks pass. Record reviewer asset size and rerun the measured fixture workload if the changes affect its runtime or asset inputs. Close AC04 after the same candidate has both a successful hosted run and a successful standard Compose run.

## Task 4. Collect the one-account Login.gov evidence

**Owner:** Authorized sandbox account holder with an agency reviewer and an engineer recording outcomes. **Dependency:** Use a candidate with the reviewer fixes and passing fixture checks.

- [ ] Use the existing [human-assisted launcher](../../demo-v2-scenarios.md#human-assisted-actual-logingov-profile) and registered profile. Record approved settings and returned claim presence in sanitized form. Verify public bundle discovery before sign-in, human MFA, cancellation, a rejected callback and safe return. Exercise approved basic actions, unknown assurance and unsupported stronger actions. Confirm fixture issuer and assurance controls are rejected by real mode.
- [ ] Edit and consent to all five bundles and record which selected agencies receive calls. Submit a request, verify the correct reviewer queue and negative privileged routes, then approve and launch. Exercise denial, additional information and cancellation on separate requests. Use an agency-owned schedule to exercise activation, suspension, resumption, expiry and revocation. Use wall clock in real mode. Sign out and sign in again as the same person and verify continuity without reviving terminal access.
- [ ] Observe per-service subscriptions, approval/revocation invalidation and retirement on expiry, logout and withdrawal. Use owned agency operations to interrupt and restore one synthetic agency or delivery path. For the outage case, use an environment that permits independently stopping or isolating that agency while the real provider connection stays healthy. Verify the other agency remains usable and current authorization denies a revoked grant. Inspect sanitized CAX, reviewer, catalog and event surfaces for the criterion-specific privacy canaries.
- [ ] Map the evidence to E9.1.LG01–LG03, E9.2.LG01–LG02, E9.3.LG01–LG03, E10.1.LG01–LG03, E10.2.LG01 and the single-account cases in LG02, E11.1.LG01–LG02, E11.2.LG01–LG02, E11.3.LG01–LG02, E12.1.LG01–LG03, E12.2.LG01, E12.3.LG01, E13.1.LG03 and E13.2.LG01–LG02. Record the one-account portion of E13.3.LG01. Close E13.2.AC09 only when both the unattended fixture run and the separately recorded human run pass.

## Task 5. Verify isolation with a second real account

**Owner:** Two authorized sandbox account holders and a reviewer. **Dependency:** A second authorized account. The review identified one available account.

- [ ] Account A creates consent, a pending request, a grant, a verification continuation and a subscription in the relevant cases. Retain opaque test references privately. After local logout, sign in as B through human MFA and exercise back-navigation, stale callback, request lookup/response/cancel, reused operation key, grant lookup and late agency delivery.
- [ ] Verify B sees only B's consent and service state. Record denial of access to A's request, grant and continuation, plus rejection or harmless discard of stale delivery. Reauthenticate as A and confirm its agency continuity. Exercise the permitted agency reset only on owned synthetic state, with a check that unrelated agencies and provider state are preserved.
- [ ] Record E9.2.LG03, E10.2.LG02–LG03, E11.2.LG03, E12.2.LG02, E12.3.LG02, E13.2.LG03 and the second-account portion of E13.3.LG01. Cross-reference the applicable #10 and #34 baseline gates. Include the real-account accessibility case in Task 7.

## Task 6. Exercise the registered client certificate rollover

**Owner:** Authorized Login.gov Partner Portal administrator and sandbox account holder. **Criteria:** E13.3.LG02 and #32.LG02.

- [ ] Use the [rotation runbook](../../logingov-sandbox.md#rotation-failure-and-rollback). Confirm a successful old-key sign-in. Register the new public certificate alongside the old one and verify a fresh login with each during overlap using the corresponding gateway key.
- [ ] Switch the gateway to the new key and verify that the same user retains their agency account, request and grant history across fresh sign-in. Verify the rollback path while the old certificate remains registered. Then retire the old certificate and record the expected old-key failure and new-key success using the authorized test profile.
- [ ] Record fingerprints or approved nonsecret identifiers, timestamps, outcomes and continuity checks. Keep the result separate from local agency TLS and signing-key rollover.

## Task 7. Record independent accessibility and handoff

**Owners:** Independent accessibility reviewer and independent engineer. **Criteria:** E10.3.AC05, E10.3.LG01–LG03, E13.3.AC05, E13.3.AC09 and baseline #31 and #37.

- [ ] Run automated accessibility, keyboard and mobile checks on the candidate. Have an independent reviewer use a screen reader for discovery, real Login.gov redirect/MFA/return and cancellation, consent, request, agency reviewer decisions, launch, expiry and logout. Exercise history and a second account with Task 5. Record browser and assistive technology versions, focus and announcements, and classify findings by CAX or provider surface.
- [ ] Fix and rerun CAX findings. Preserve provider observations and any unresolved findings in the accessibility record. Check each criterion only after its required evidence exists.
- [ ] Have a different engineer start from a clean checkout using only documented setup, approved access and their own authorized account. Record readiness, the full walkthrough and the recovery and rollback steps. Update instructions for any undocumented dependency and repeat the affected steps.

## Task 8. Verify private staging and close the ledger

**Owner:** Authorized staging operator with an independent reviewer. **Dependency:** Approved participant-limited HTTPS environment and signed Login.gov configuration. **Criteria:** Roadmap #39, applicable #33/#35/#36/#37 gates and E13.3.AC06 deployed scope.

- [ ] Review `deploy/compose.staging.yaml` and `docs/deployment.md` for Login.gov support. The existing staging instructions assume ID.me. Prepare an explicitly selected Login.gov profile with registered HTTPS callback, approved egress, distinct role origins, mTLS, scoped key mounts, synthetic agency databases and restricted participant access. Test the configuration before deploying the immutable candidate.
- [ ] Verify readiness and the authorized walkthrough. Inspect ingress, logs and telemetry using synthetic canaries. Exercise shutdown and rollback, including database schema compatibility or restoration into an isolated database. Record image digests and sanitized results. Close any remaining #36 workload boundary with the approved synthetic harness or an explicit measured exception. Keep workload traffic inside owned fixtures and synthetic agencies.
- [ ] Reconcile the ledger, source matrix, generated evidence mapping and the relevant issue checklists against the candidate and all recorded results. Mark each item verified only after its full criterion passes. Record unresolved gates and any explicit exceptions with their owners. Obtain the release decision after the evidence review.
