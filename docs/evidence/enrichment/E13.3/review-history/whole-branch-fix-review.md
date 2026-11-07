# Whole-branch fix — scoped re-review

Reviewed the combined child `ab4a2f029fa204d35d0fe19efc3ac919ab24157e..5420cb82b1e8f86b1b53f4ddc3fc294637da05f8` against the four original Important findings and color-warning Minor, including the full source/test diff, the structural evidence diff and retained fix report. Scope was the fix and new breakage it introduces, not another whole-branch pass. No test, build, browser, provider, private-state or 601-second workload was rerun. HEAD and the working tree were not changed.

## Original findings

1. **Foreground subscription retry and renewal — ADDRESSED.** `internal/portal/routing.go:383` starts foreground registration for consented services under the existing composition deadline; `internal/portal/subscriptions.go:21` caps the reserved lease by supporting idle/absolute, consent and configuration expiry, and advances the affected service revision on reservation and completion. Failed early renewal restores a still-valid old lease; completion is passive, guarded against withdrawn consent, logout and stale binding, and best-effort retirement does not grant authority. The focused tests cover initial failure and retry, an active session past 15 minutes, cache-gap invalidation, coalescing, late completion and withdrawal (`internal/portal/subscriptions_test.go:366`). The existing protected-action fresh agency decision remains separate.

2. **Unbounded reviewer sessions — ADDRESSED.** `internal/agencyhttp/reviewer.go:355` expires abandoned sessions at admission and enforces a 10,000-live-session ceiling while holding the same mutex, with no live-session eviction. Tests cover exact idle expiry, full admission, concurrent admission, logout and repeated cleanup (`internal/agencyhttp/reviewer_test.go:656`).

3. **Reviewer network and unknown-outcome feedback — ADDRESSED for the original paths, with a new Important sign-in race below.** `agency-web/src/App.tsx:26`, `:51`, `:83` catch fetch and JSON failures, guard late responses with the session epoch, clear failed passwords, and provide an explicit same-body/same-version/same-key decision retry. Component tests exercise rejection, malformed results, retry and expiry/logout. Their fake client demonstrates request identity, not real server-side exactly-once execution; agency idempotency remains separately tested. Ruling 15 deliberately clears the private retry on logout, expiry or reload and requires agency queue rediscovery and a deliberate next action; this is consistent with shared-device clearing and does not claim cross-session replay.

4. **Fresh setup documentation — ADDRESSED.** `README.md:56` and `docs/local-containers.md:8` select the delivery branch, install both UI dependency sets and identify all four agencies and reviewer base-relative ports. The recorded clean-checkout build supports the stated local setup scope; independent human handoff and the registry-backed image build remain open.

5. **Color warning — ADDRESSED for the controlled runner.** `scripts/journeys.py:40` sets one color convention and removes the competing environment variable; the retained current desktop/mobile and verification logs each show eight passing tests without the warning. Historical warnings remain intact. Historical Go stat-cache warning is also retained with its original scope.

## New findings

### Critical

None found.

### Important

1. **Overlapping successful sign-ins can bind the displayed reviewer to another reviewer's cookie.** `agency-web/src/App.tsx:52` increments an epoch but permits multiple concurrent form submissions; `:55` ignores an older result after a newer submission. Each successful `/api/reviewer/session` response independently sets the host session cookie (`internal/agencyhttp/reviewer.go:369`), and a browser processes `Set-Cookie` even if the corresponding JavaScript continuation is subsequently ignored. If reviewer A's successful response arrives after reviewer B's successful response, the UI stays labeled B while the cookie becomes A's; the next queue GET can return A's agency-local records under B's displayed identity. A mutation may also fail because the UI holds B's CSRF token. The added late-response test (`agency-web/src/App.test.tsx:309`) covers a rejected earlier login, not two successful responses and actual cookie ordering. Serialize login admission in the UI and prevent repeated submit while a login is pending; also ensure any other session-changing request cannot race an accepted login. Test out-of-order successful sign-ins with a real browser/HTTP endpoint or faithful cookie jar and assert that displayed identity, cookie-bound queue and CSRF identity agree. This is reviewer data separation and correctness, not a claim of upstream-provider compromise.

### Minor

None newly found within this scoped fix.

## Evidence assessment

The retained local owned-PostgreSQL race report gives 85.43% all-source Go coverage; citizen and reviewer frontend reports each exceed 85% on all four metrics. Reported native runs comprise 34 passed tests across 25 isolated fixture groups, and fixture-artifacts Compose reports one browser case, seven checks and cleanup. `e94fcab..f2aa547` changes only `agency-web/src/App.test.tsx`; the later final child changes documentation/evidence only. These reports support the measured runtime scope, not actual-provider acceptance.

I parsed the current workload data: 200 sessions split 40 per bundle; 12,020 warm and 1,200 uncached samples, zero failures/drops/unavailable, monotonic 601.002074291 and 60.002120167 seconds. Recomputed nearest-rank p95 values match 13.861125 and 13.225708 ms. Sampled six-app RSS reaches 206,576 KiB; provider, PostgreSQL and load tool are separately reported, and samples are not a continuous peak. The report retains the failed checkout-cleanup preflight: the checker matched itself and the shell continued removal without `set -e`; separate fixture cleanup and post-removal no-live-path checks are reported, not falsely relabeled as a passed preflight.

## Declined to judge

- Actual human Login.gov complete journey, two-account isolation and client-certificate rotation: unperformed against this integrated runtime; synthetic profile results do not substitute.
- Manual assistive-technology review, independent engineer handoff, hosted CI, private ingress/deployment and the standard registry-backed container build: remain open and were not exercised.
- Live ID.me, other real providers and live agency integration: held or outside the authorized scope.
- Exact continuous memory peak and energy/carbon: not measured by the retained point samples.
- Cross-session automatic decision recovery: deliberately excluded by Ruling 15; the prior reviewer’s private retry is cleared and a later reviewer reconciles through the agency queue.

## Verdict

**SPEC: Changes required** for the new reviewer identity/cookie race; the four original findings and color warning are addressed.

**QUALITY: Changes required** until concurrent successful authentication is serialized and its browser cookie ordering is tested.

**Ready for branch delivery: No, pending disposition and correction of the new Important finding.** Release acceptance additionally remains gated by the independent external checks above. No Critical finding and no newly discovered Minor finding in this scoped review.
