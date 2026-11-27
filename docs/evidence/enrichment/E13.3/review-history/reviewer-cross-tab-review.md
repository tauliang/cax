# Reviewer cross-tab binding — narrow review

Reviewed the sibling tree comparison `76af7aff3dceac404326f65df111974248a56fb8` to `a8b040ab31cf289f3630d7a61871eac14fdff9c9`, the cross-tab section of the fix report, the complete review package's structural/evidence sections, the changed handler, frontend, contracts and focused tests. Both candidates are amended children of `ab4a2f0`; no ancestry is implied. This review covers the cross-tab residual and directly introduced breakage only. I did not rerun tests, builds, browsers, providers or workloads, and made no checkout/index/branch changes.

## Disposition: ADDRESSED

`internal/agencyhttp/reviewer.go:84` verifies the page's session binding against the cookie before touching idle time or allowing a private operation. The session GET alone is a bootstrap read; mutations additionally require the configured Origin. A stale or missing binding returns 401 without setting a cookie, so the stale page cannot read or alter the active reviewer's agency data, sign out that reviewer, or extend that reviewer's idle lifetime.

`agency-web/src/App.tsx:27` binds queue reads to the synchronously installed active session, and `:77` binds detail reads; `agency-web/src/Grants.tsx:8` binds grant reads. Existing decision and logout requests also use the session binding. A 401 clears the affected page's private UI through its epoch guard instead of replaying the decision. The reviewer OpenAPI contract and generated types reflect the new required header and 401 behavior.

The focused handler regression (`internal/agencyhttp/reviewer_test.go:746`) checks mismatched and missing bindings, private reads, mutation/logout refusal, no cookie clearing or idle extension, valid current identity and origin requirements. The browser regression (`web/e2e/reviewer-multitab.spec.ts:42`) uses two pages in one cookie jar against the actual local agency handler, with sequential changes and delayed login responses for each identity. A loopback proxy delays real response headers and rewrites Origin to the configured local reviewer origin; the proof does not test actual external ingress or production proxy behavior. It checks stale reads/mutations/logout, active-session reads and a valid agency-admin mutation. The existing one-page HTTP-cookie and native reviewer tests are separately reported passing. The earlier failure of a combined test group remains retained, with its suggested rate-limit explanation explicitly unproven.

## Direct new findings

**Critical: none. Important: none** within this narrow review.

## Evidence assessment

The recorded fresh owned-PostgreSQL race run reports 85.52% all-source Go statement coverage, and current reviewer UI coverage exceeds 85% for all four metrics. Current native reviewer and cross-tab groups report 2/2 and 3/3 passes in separate fresh fixtures; affected timed-grant and failure-recovery groups each report a pass. Earlier full native and fixture-artifacts Compose results remain historical rather than being attributed to the changed backend.

I parsed the retained current synthetic workload: 200 sessions across five bundles, 12,020 warm and 1,200 uncached samples, no recorded failures, drops or unavailable responses. The nearest-rank p95 values independently reproduce 13.861167 ms and 13.319041 ms; monotonic durations are 601.002125042 and 60.002086208 seconds. Maximum sampled six-app RSS is 205,760 KiB; sample, shared-page and separately reported database/provider/load-tool limits remain explicit. This is fixture evidence, not an actual-provider test or a continuous RSS peak.

## Declined to judge

- Original four whole-branch findings, the color warning and same-page correction: closed in prior scoped review; not reopened here.
- Actual Login.gov full human journey, two-account isolation and certificate rotation; manual assistive technology, independent handoff, hosted CI, private ingress/deployment and standard registry-backed image build: not performed and remain open.
- Live ID.me, new providers and live agency integration: held or outside scope.
- Continuous RSS peak and energy/carbon: not measured by the point-sampled synthetic workload.
- Automatic cross-session decision recovery: deliberately excluded by Ruling 15; private retry state clears at logout, expiry or reload.

## Verdict

**SPEC: Approved** for this residual. **QUALITY: Approved** for the scoped cross-tab correction; no direct new Critical or Important finding.

**Ready for branch delivery: Yes**, subject to the controller's stated tree-equivalence check and normal authorized branch push. This is not release acceptance: real-provider, human, hosted, private, standard-build and independent-handoff gates remain open.
