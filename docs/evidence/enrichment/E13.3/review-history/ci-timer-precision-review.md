# Hosted CI timer precision — narrow review

Reviewed `836d5b0d8255e3acf11e3c148639a61ef75be188..17aff0cf9af7370d69be274a205c2bd356c20dc5`, the 51,919-byte review package, current test and delivery scheduling code, pgx timestamp encoder, and retained hosted/local evidence. Scope is the timer test oracle and direct test breakage only; prior application, security and portability findings are not reopened. No test, build, provider, checkout, index or branch operation was rerun or changed. The working tree contains the controller's separate uncommitted Ruling 19 prose, which this review did not modify.

## Disposition: ADDRESSED

The hosted log records a 59.999999384-second scheduled duration where the old test demanded exactly one minute. The pgx binary timestamp encoder truncates nanoseconds to microseconds (`pgtype/timestamptz.go:173`), explaining the discrepancy for a sub-microsecond fake clock. The corrected test (`internal/agency/delivery_test.go:128`) uses deterministic aligned and fractional clock values, reads `expires_at` from PostgreSQL with `INSERT ... RETURNING`, independently asserts the expected microsecond truncation, and compares the next timer exactly to the persisted deadline minus current time. It advances to that stored expiry and checks the exact remaining validity-bound idle timer.

The existing rollback silence, committed notification, no-idle-polling, expiry cleanup and shutdown checks remain; timer waits now have bounded failure diagnostics. No production source, duration bound, tolerance or skip changed. The retained local fractional baseline reproduces the failure and ten repeated race iterations of both new cases pass. The all-package owned-PostgreSQL race report records 85.49% (7,738/9,051) Go coverage. The initial `initdb` setup failure is separately retained and its immediate cause correctly remains unknown.

## Direct findings

**Critical: none. Important: none** within this scoped test-only correction.

## Evidence and limits

The hosted run reached Go tests and failed the single agency timer test; it did not establish later hosted workflow success. The fix's local targeted and full race reports support the revised oracle, but an actual hosted rerun remains open. Only `internal/agency/delivery_test.go` changed among code/build/test inputs; prior UI, native and workload evidence retains its recorded source/binary scope. Ruling 19 records the test correction and planned backup/exact-lease handling; this review does not perform or certify the Git operation.

## Declined to judge

- Previously reviewed application, security, and temporary-directory portability behavior: outside this narrow test-oracle correction.
- Hosted CI success and later workflow steps: no corrected hosted run has completed.
- Actual provider, manual accessibility, independent handoff, private deployment and standard registry-backed build: not exercised and remain open.
- New performance or browser measurements: test-only source change, and no fresh workload or UI run is claimed.

## Verdict

**SPEC: Approved. QUALITY: Approved.** The hosted precision failure is addressed without weakening the test's exact persisted-boundary assertions; no direct new Critical or Important finding.

**Ready for branch delivery: Yes**, subject to the controller's tree-equivalence, backup and exact-lease checks. Hosted CI and other external release-acceptance gates remain open.
