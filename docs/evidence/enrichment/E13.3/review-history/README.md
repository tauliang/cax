# Whole-branch review history

This is the chronological review record for the E9–E13 branch. Earlier reviews
and their findings and limitations are retained in full. The latest [fixture-boundary re-review](ci-timed-fixture-boundary-review.md) approves the correction with no direct new Critical or Important finding and preserves its observer-probe qualification. The earlier [hosted run 41418166787](https://github.com/tauliang/cax/actions/runs/41418166787) passed, while the later [run 41423203851](https://github.com/tauliang/cax/actions/runs/41423203851) failed a timed journey; the [timed-completion review](ci-timed-completion-review.md) approves the test-only phase correction, which awaits a hosted rerun. The [hosted-evidence review](final-hosted-evidence-review.md) then identified one Important historical-result provenance label issue; the [scoped provenance re-review](final-hosted-provenance-review.md) approves that correction, with no direct new Critical or Important finding. The latest [proxy bounded-failure review](ci-reviewer-proxy-review.md) identifies an Important post-header body deadline gap; a local correction and narrow re-review follow. Earlier references below to hosted verification or review being pending describe their historical dates; remaining external acceptance gates stay open.

1. [Whole-branch review](whole-branch-review.md): changes required, with four
   Important findings and one Minor observation.
2. [Combined fix review](whole-branch-fix-review.md): original findings
   addressed; identified an Important same-page sign-in/cookie race.
3. [Reviewer sign-in security review](reviewer-login-security-review.md):
   same-page correction verified; identified the Important cross-tab residual.
4. [Cross-tab binding review](reviewer-cross-tab-review.md): residual addressed;
   SPEC and QUALITY approved, no direct new Critical or Important finding.
5. [Hosted CI portability review](ci-portability-review.md): after the [first
   hosted failure](../ci-portability/hosted-failure.txt), the [local correction
   and evidence](../../E13.3.md#prior-hosted-ci-portability-correction--november-2-2026)
   addressed the temporary-directory issue; SPEC and QUALITY approved, with no
   direct new Critical or Important finding. The subsequent hosted rerun is
   recorded below.
6. [Hosted CI timer precision review](ci-timer-precision-review.md) — November 2,
   2026: after the [second hosted failure](../ci-timer-precision/hosted-failure.txt),
   the [local correction and evidence](../../E13.3.md#prior-hosted-ci-timer-precision-correction--november-2-2026)
   addressed the test oracle; SPEC and QUALITY approved, with no direct new
   Critical or Important finding. A corrected hosted rerun remains open.

7. [Hosted CI formatting review](ci-formatting-review.md) — November 2, 2026: the two test files exactly match `gofmt` of their base versions, with no semantic change or generated drift. SPEC and QUALITY approved; no direct new Critical or Important finding. Hosted browser stages and the full rerun remain pending.

8. [Hosted CI coalescing review](ci-coalescing-review.md) — November 2, 2026: coalescing and cache ordering addressed; identified a related pre-existing Important final-delivery authority gap during unresolved verification. A narrow correction and re-review follow.

9. [Dashboard verification-authority review](ci-verification-authority-review.md) — November 2, 2026: the blocked-sibling privacy gap is addressed. The report retains its initially disputed snapshot-to-write finding and its explicit withdrawal after checking the authorization decision semantics. Revised SPEC and QUALITY approved; no direct new Critical or Important finding. Hosted rerun remains pending.

10. [Timed-journey harness review](ci-timed-journey-review.md) — November 2, 2026: the controlled event-order correction is addressed; a new Important fixture-destination binding finding requires correction and narrow re-review. The exact cause of the hosted failure remains unproved.

11. [Timed fixture-boundary re-review](ci-timed-fixture-boundary-review.md) — November 2, 2026: mixed destinations are rejected before use; revised SPEC and QUALITY approved, no direct new Critical or Important finding. The report qualifies the private observer probe marker; source inspection and always-on guard assertions supply the rejection evidence. Hosted rerun remains open.

12. [Hosted evidence review](final-hosted-evidence-review.md) — November 2, 2026: named hosted success and partial AC04 are supported; an Important result-context provenance correction and narrow re-review follow.

13. [Hosted provenance re-review](final-hosted-provenance-review.md) — November 2, 2026: historical contexts, named hosted coverage/native results and the final measured workload are correctly separated. SPEC and QUALITY approved; no direct new Critical or Important finding. This approves the data-only correction and does not assert a future commit has run CI.

14. [Timed completion review](ci-timed-completion-review.md) — November 2, 2026: demonstrated scheduled-review overlap addressed through test phase ordering; SPEC and QUALITY approved, no direct new Critical or Important finding. The precise earlier hosted internal cause remains unproved; the corrected test awaits hosted CI.

15. [Reviewer proxy bounded-failure review](ci-reviewer-proxy-review.md) — November 2, 2026: prior failure/cleanup scope supported, with an Important post-header body deadline gap requiring a narrow correction and re-review.

16. [Reviewer proxy body-deadline re-review](ci-reviewer-proxy-body-review.md): ADDRESSED; SPEC and QUALITY approved, no direct new Critical or Important finding. Hosted verification remains separate.

The separately retained [T15 task review](../task-review.md) covers historical
AC02 mapping and is not the whole-branch verdict. [Implementation decisions](../../implementation-decisions.md)
retain all 26 rulings and their costs. Actual provider and human acceptance,
independent accessibility and handoff, private deployment, live
ID.me and standard registry-backed image build remain open.
