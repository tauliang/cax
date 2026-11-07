# Dashboard verification authority — narrow fix review

Reviewed `d6d6c03be0a90a1f4d606aee190d2b94916b3632..adc8164820469f91339c066301ea321a1bf3c99a`, the complete review package, the authority-fix report, affected dashboard and continuation source, focused tests and current-runtime evidence. Scope is the unresolved-verification/readiness final-dashboard finding and direct breakage only; coalescing/ordering and prior findings are not reopened. No tests, builds, browser, provider, checkout, index or branch operation was rerun or modified.

## Disposition: NOT ADDRESSED fully

The added guards correctly block the demonstrated interleaving where recovery becomes unresolved, or readiness is lost, while an agency sibling is blocked. The retained red/green test exercises actual unknown verification completion, recovery before and after the blocked call, readiness loss and the unchanged-authority path (`internal/portal/verification_test.go:461`). However, the final guard uses an unlocked session snapshot and does not serialize the final authority decision with private response delivery, leaving the narrower race below.

## Direct residual finding

### Important — verification can become unresolved after the final snapshot but before private response delivery

At `internal/portal/routing.go:498`, `s.load` passively copies the current session and releases the transient store lock. The guard at `:503` tests that copy, then builds and writes a 200 dashboard at `:506`–`:514`. Concurrently, `internal/portal/verification.go:219` can install `UnresolvedVerification` after that snapshot and before the response write. The gateway completion can then enter an unknown outcome while the older dashboard is still allowed to send its cached private status. Readiness can similarly change after its atomic check. The new test places recovery/readiness loss before the blocked sibling is released, so the final snapshot observes it; it does not control the interval after the last snapshot. This is the same final-delivery authority issue in a narrower interleaving, not a protected-action authorization bypass.

Coordinate the final authority check and response delivery with the transitions that install the recovery block (and readiness loss), so a completed block cannot race an earlier snapshot into a subsequent private write. Use appropriately scoped synchronization and preserve passive idle, bounded deadlines and unrelated sessions. Add a deterministic regression that pauses after the last snapshot/check, establishes actual unknown completion or readiness loss, and then releases response serialization; verify no private 200 is written after the block and valid unchanged-authority/recovery paths still work.

**Critical: none. Other direct new Important findings: none** within this scoped review.

## Evidence and limits

The retained focused race run reports ten repetitions; the full owned-PostgreSQL Go race report gives 85.51% all-source statement coverage; the current native synthetic verification group reports 9/9 passes with owned cleanup. The initial test-fixture panic is represented by a clearly labeled reconstructed excerpt because the raw log was overwritten; the actual red and final green logs are retained.

I parsed the current synthetic workload: 200 sessions, five bundles, 12,020 warm and 1,200 uncached samples, zero recorded failures, drops or unavailable responses. Nearest-rank p95 independently reproduces 13.542625 ms and 13.30775 ms; monotonic durations are 601.000396667 and 60.002148958 seconds. Maximum sampled six-app RSS is 205,216 KiB. Sampling/shared-page limits and database/provider/load-tool boundaries are explicit. Earlier coalescing-only and aborted workloads remain historical, not substitutes for current measurement.

## Declined to judge

- Coalescing/ordering and unrelated prior whole-branch findings: previously reviewed; outside this narrowly scoped authority fix.
- Actual provider, two-account/certificate, manual accessibility, independent handoff, hosted rerun, private deployment and standard registry-backed build: not exercised and remain open.
- Continuous RSS peak and energy/carbon: not established by point samples.

## Verdict

**SPEC: Changes required. QUALITY: Changes required.** The reported blocked-sibling case is fixed, but the final snapshot-to-write authority race remains.

**Ready for branch delivery: No**, pending disposition and correction of the Important residual. External release-acceptance gates remain separately open.

## Clarification and revised disposition

After re-reading E11.2 and the continuation, privacy and final-sweep requirements, **I withdraw the Important residual and the earlier delivery-blocking verdict above**. I cannot identify a binding criterion requiring a dashboard response whose final authorization decision occurred before the recovery marker to finish writing its bytes before that marker may commit. E11.2 requires binding, rejection after expiry/withdrawal/logout, and that late callbacks not restore private data; Ruling 14 specifies a final non-I/O authority sweep. Ruling 7 blocks old authority after an unknown replacement. Those support a current final decision point, but do not establish wire-write serialization for an already-authorized overlapping read.

The final passive `s.load` is serialized with the update installing `UnresolvedVerification`: if the marker commits before the snapshot, the new guard returns 409; if the snapshot precedes the marker, the overlapping dashboard can be linearized before recovery began. The final consent, revision and validity checks apply the captured authority at that decision point. The response contains a bounded display status, and protected operations still obtain a fresh agency decision. A later recovery block does not make this earlier admission a new protected operation or reestablish old authority. The separate reviewer-detail path has an explicit stronger logout-delivery serialization implementation; that does not by itself impose the same contract on this dashboard.

This model has an explicit limit: an already-authorized response can finish network delivery after a concurrent recovery block, expiry or withdrawal. It does not guarantee that already-sent bytes can be recalled, or that a slow client has finished receiving them at the transition. A stronger wire-delivery guarantee would require an expressly specified ordering contract and bounded per-session coordination; holding the global session-store mutex across network I/O would create unnecessary cross-session blocking and slow-client risk. My earlier pause-after-snapshot scenario demonstrates overlapping response delivery, but not a violation of the stated snapshot semantics; it is not an actionable Important finding under this scope.

**Revised disposition: ADDRESSED. SPEC: Approved. QUALITY: Approved.** No direct new Critical or Important finding. The original blocked-sibling case is covered, and the final passive snapshot rejects a marker already committed at the authorization point. **Ready for branch delivery: Yes**, subject to the controller's backup, tree-equivalence and exact-lease checks. Hosted CI and other external acceptance gates remain open.
