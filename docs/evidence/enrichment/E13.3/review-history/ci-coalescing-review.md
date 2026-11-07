# Hosted CI coalescing correction — narrow review

Reviewed `8046e751a6749391b09edb2ad62481b4ec18549f..d6d6c03be0a90a1f4d606aee190d2b94916b3632`, the review package, coalescing fix report, affected portal source/tests, final response authority checks and scoped evidence. No tests, builds, browser or workload were rerun, and no source, checkout, index or branch state was modified.

## Coalescing finding: ADDRESSED

The retained hosted failure and deterministic late-captured-miss regression support the reported trigger. `internal/portal/routing.go:298` rechecks the live cache inside singleflight without touching idle, and checks consent, binding, revision, readiness, configuration and unresolved verification before using it. Manual refresh uses a distinct flight key and bypasses both cache reads. Successful network fetches receive a saturating monotonic sequence, and a newer valid success wins over an older completion (`:316`, `:341`); a later failed fetch does not displace a prior successful result. Existing timeouts and semaphore limits are unchanged. Targeted regressions cover late misses, cache-reuse/manual overlap, success and failure ordering, invalidation/logout and passive idle expiry. The final corrected idle test uses a still-valid upstream response rather than the initial expired fixture.

## Directly related authority finding

### Important — an in-flight cached dashboard can return after verification recovery blocks private data

`internal/portal/routing.go:308` can now reuse a cache entry after a captured miss, but the final dashboard checks at `:459` and `:483` call `sameData` (`:493`), which does not check `UnresolvedVerification`. A dashboard may obtain a cached status for service A, then wait for another agency; while it waits, `internal/portal/verification.go:217` installs an unresolved verification marker and begins gateway completion. If that completion has committed but its response is lost, or is still unknown, the marker remains while generation, binding and revision can remain unchanged. On release of the sibling, the dashboard can return A's previously obtained private status even though `authenticate` blocks new private requests during recovery (`internal/portal/server.go:373`). The existing verification expiry test checks requests started after the marker, not an already-running cache-reuse/dashboard response. This final-sweep gap **predates** this correction; it is raised here because the new cache-reuse path is explicitly required to preserve authority through final return. It is not a protected-action authorization bypass.

At the final delivery boundary, check the current unresolved-recovery state and readiness along with the existing session, consent, revision and validity conditions, and fail closed without extending idle. Add a deterministic regression with cached A, a blocked sibling B, an unresolved verification/unknown completion established before B releases, and assert no old private status is returned; include the new inside-flight cache reuse and appropriate recovery/session cases.

**Critical: none. Other direct new Important findings: none** in this scoped review.

## Evidence and limits

The reported full owned-PostgreSQL race run has 85.58% all-source Go coverage. The current local native delivery/manual-refresh journey reports one passing test and owned cleanup; earlier UI coverage remains in its original source scope. The cancelled benchmark is retained as failed/incomplete rather than treated as passing.

I parsed the replacement workload: 200 sessions, 40 per bundle; 12,020 warm and 1,200 uncached samples, no recorded failures/drops/unavailable responses. The nearest-rank p95 values independently reproduce 13.498125 ms and 13.273833 ms, and monotonic durations are 601.0021305 and 60.00205075 seconds. Maximum sampled six-app RSS is 206,176 KiB; the report discloses sample/shared-page limits and separately reports database, provider and load tool. This is local synthetic proof, not actual-provider or a continuous RSS measurement.

## Declined to judge

- Unrelated whole-branch and prior security/CI findings: outside this narrowly scoped correction.
- Actual provider, manual accessibility, two-account/certificate, independent handoff, hosted rerun, private deployment and standard registry-backed build: not exercised and remain open.
- Continuous RSS peak and energy/carbon: not established by point samples.

## Verdict

**SPEC: Coalescing failure addressed; changes required for the related final-return authority gap.**

**QUALITY: Changes required** pending a disposition and focused regression for the pre-existing unresolved-verification overlap, which the new cache-reuse path can also reach.

**Ready for branch delivery: No, pending disposition of the Important authority finding.** External release-acceptance gates remain separately open.
