# Whole-branch review — E9–E13

Reviewed base `603b9d3bfaea00b3cb8a6c07824b630b2bf81236` through HEAD `ab4a2f029fa204d35d0fe19efc3ac919ab24157e`, including 15 story commits and preserved user commit `8f2fdfa`. Read in passes: the controller brief and binding constraints, plan, story criteria, implementation decisions and deferred findings; the unabridged 18,304,740-byte diff has 522 sections (214 evidence and 308 other), with the 1,987,486-byte source diff used for source-oriented review. Inspected cross-story authority, event/subscription lifecycle, reviewer and browser separation, deployment and migration paths, contracts, test and acceptance evidence. This is not a line-by-line certification of every one of the 609,333 added lines: large measurement arrays were parsed structurally and other areas sampled in focused passes. The checkout and tests were not mutated or rerun.

## Strengths

- Deployment validation requires signed, separated public origins and keys, matches declared service capability families to allowed actions, and compares action requirements with agency policy (`internal/deployment/deployment.go:402`, `:416`, `:492`). The previously deferred capability inconsistency is addressed.
- Protected agency operations use scoped consent and fresh gateway assertions; dashboard data is bound to session, consent, revision and validity and gets a bounded retry/final sweep on racing invalidation (`internal/portal/routing.go:148`, `:337`, `:445`). Agency-owned grant transitions keep version, audit and event work transactional, while separate security and business time preserve security validity.
- Event receipt authenticates a pinned agency and signature and makes deduplication, revision changes and cache eviction atomic; event data is not an authorization decision (`internal/portal/subscriptions.go:80`, `internal/portal/events.go:25`). Delivery is bounded with four workers, deadlines, leases and retry (`internal/agency/delivery.go:21`, `:47`, `:170`).
- Versioned reviewer conflict handling now sends a structured result only when there is an authoritative result and uses 400 for invalid preconditions (`internal/agencyhttp/reviewer.go:285`, `:371`; `api/reviewer.yaml:119`). This resolves the previously deferred 409 schema concern.
- Privacy failure evidence records 91/91 readable captured browser API responses and 7/7 forwarded launch responses, and explicitly limits APIRequestContext to collected bodies (`web/e2e/privacy-scan.ts:1`, `docs/evidence/enrichment/E13.3/failure-postfix.json`). Previously swallowed body reads are now counted and fail the scan. Deployed ingress and telemetry remain pending.
- The original 169 criterion and planned-verification fields match `f70373c` and are LF; the matrix maintains separate real/manual/hosted gates. Retained final synthetic workload has 200 sessions across five bundles; a direct parse of 12,020 warm samples reproduces 13.74725 ms p95, and the 1,200 uncached samples reproduce 12.9185 ms. The assessment explicitly separates point-sampled RSS and fixture-only scope. Earlier failed runs remain visible.

## Issues

### Critical

None found.

### Important

1. **Active sessions silently lose event invalidation after the initial lease.** `internal/portal/subscriptions.go:30` limits each subscription to 15 minutes, but the only registration callers are new consent (`internal/portal/auth.go:250`) and verification replacement (`internal/portal/verification.go:281`); repeat consent skips already-connected services at `internal/portal/auth.go:226`. A session with ordinary user activity can remain valid for 60 minutes. After 15 minutes the agency no longer emits usable invalidations for that session, and an initial failed registration is likewise never retried. An ordinary cacheable interaction can therefore show a stale tile for up to 120 seconds after a change even with a healthy event channel. Protected operations retain fresh agency authorization; this is an invalidation/availability defect, not an authorization bypass. Reestablish missing or expiring subscriptions on bounded foreground user activity under the current binding, session and idle deadline; preserve safe cleanup and races without polling or extending idle time. Cover active sessions past 15 minutes, transient initial failure, renewal, withdrawal/logout and late responses.

2. **Reviewer sessions accumulate indefinitely.** `internal/agencyhttp/reviewer.go:78` removes an expired session only when that exact cookie is presented, while `:350` inserts a new entry for every successful login. An abandoned cookie is never presented again, so repeated successful logins leave expired session objects for the life of the process; the per-IP rate limiter slows but does not bound growth. This can exhaust reviewer service memory. Add expiry cleanup and a bounded, fail-closed session admission policy, retaining idle/absolute limits and concurrent-session/logout correctness; exercise repeated logins and expiry under a controlled clock.

3. **Network failures leave reviewer login, queue and decisions without feedback.** `agency-web/src/App.tsx:24`, `:47`, `:77` await fetch or JSON without a catch. A rejected request produces an unhandled promise rather than an accessible error. For a decision whose response is lost, the action may already have committed, but the reviewer is not told its outcome is unknown or how to retry. The current tests cover HTTP failures and detail-fetch network failure but not these rejected paths (`agency-web/src/App.test.tsx:49`). Catch the network/parse failures with existing epoch and logout guards, clear the password on failed login, show actionable error/unknown-outcome copy, and retain the exact decision retry key until a definitive result. Add rejected-fetch and response-loss/retry coverage.

4. **Fresh setup directs the reader to the wrong branch and cannot reliably reach reviewer flows.** `README.md:56` switches to `feat/mvp`, not the delivered `feat/enrichment`, so a fresh setup follows the historical code rather than these 15 stories. `README.md:57` installs only citizen UI dependencies, while the documented native launcher and fixture-artifacts builder build both frontends (`scripts/native-local.py:90`, `scripts/compose-artifacts.py:49`); a fresh native/fixture-artifacts checkout lacks reviewer dependencies. `README.md:225` points reviewer A to port 8100, although the documented 18080 base maps it to 18100 (`scripts/compose-runtime.sh:18`, `:45`). `docs/local-containers.md:3` and `:11` still describe two agencies and the older public-port range. Correct the branch, install both UI dependency sets where needed, and document four agencies and reviewer ports relative to the configured base. Verify the instructions from a clean checkout without calling a provider; the separately required independent human handoff stays open.

### Minor

1. **Color-environment warning persists in current browser evidence.** `docs/evidence/enrichment/E13.3/browser-verification.txt:1` and `browser-fixture.txt:5` retain Node's `NO_COLOR`/`FORCE_COLOR` conflict. This is log noise, not a failed browser result, and should not be erased from historical logs. Normalize the controlled runner environment to one setting for future runs. The historical Go stat-cache warning also appears in `docs/evidence/enrichment/E13.3/build-r5.txt:2`; it is a warning with successful exit, not evidence that the separate registry-backed build passed. Use the already recorded controlled-cache result for its scope and keep the raw warning.

## Declined to judge

- Actual Login.gov end-to-end E9–E13 journey, two-account isolation, certificate overlap/retirement and actual claim inventory: not performed; an older human-reported sign-in/MFA and return and historical narrower journey are not current integrated acceptance.
- Live ID.me and additional providers: expressly held/out of scope; no provider calls made.
- Manual screen-reader, independent engineer handoff, private ingress/telemetry/deployment and hosted CI: not evidenced, so no passing claim or waiver.
- Standard registry-backed multistage container build: not established. The fixture-artifacts Compose run is a nonroot local-fixture runtime proof only.
- Production eligibility, live agencies, production scale, multi-instance persistence and energy/carbon: outside the synthetic demo or not measured.
- Historical MVP checkbox results without precise per-gate provenance: retain their recorded status, but do not independently reverify from the mapping alone.
- Exact continuous RSS peak: five-second process samples do not establish it; shared-page double counting and omitted database/provider/load-tool processes are disclosed.

## Evidence and deferred dispositions

Reported Go race/owned PostgreSQL all-source coverage is 85.45% (7,690/8,999); UI totals individually exceed 85% in all four metrics; native results report 34 passed across 25 owned fixture groups, and current fixture-artifact Compose reports one browser case and seven checks with cleanup. These were inspected as reports, not rerun. The measured 317-input fingerprint and later 322-input metadata fingerprint are separate; post-mapping runtime is unchanged as recorded. Legacy upgrade's final retained-volume proof began at schema 6 after an earlier failed second startup; old-schema migration has separate fresh coverage. Neither fixture proof nor historical real evidence proves release acceptance.

The T02 metadata and T04 409 deferred items are addressed as above. The T11 color warning persists as a minor observation; T12 privacy read failures are explicitly accounted for, and historical stat-cache noise is preserved rather than conflated with an unsuccessful exit. All 14 chronological decision records and the user clarification superseding the squash ruling were considered.

## Assessment

**SPEC: Changes required.** The event subscription lifecycle does not retain invalidation through an active session, and the fresh-checkout/reviewer instructions do not reliably exercise the delivered branch; external acceptance remains independently open.

**QUALITY: Changes required.** Unbounded expired reviewer sessions and missing network-failure/unknown-outcome feedback merit correction, with focused adverse-path tests.

**Ready for branch delivery: No, pending the four Important findings and scoped review of their fixes.** This is not release acceptance: real-provider, two-account, certificate, manual accessibility, hosted/private and independent handoff gates remain open even after local fixes.
