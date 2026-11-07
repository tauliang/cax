# Hosted CI temporary-directory portability — narrow review

Reviewed `84963b5a74e3863987914029a731d43ff2702fde..532b3ce62c5b229a86da0f3c28b515725df72f22`, the 68,284-byte review package, the portability fix report, affected harnesses/tests and retained hosted/Linux/local evidence. Scope is the hosted temporary-directory failure and direct breakage from its correction; previous application and security reviews are not reopened. No tests, provider interactions, builds, checkout, index or branch state were changed or rerun.

## Disposition: ADDRESSED

The retained hosted log identifies the failure: `scripts/conformance.py` attempted `mkdtemp` in absent `/private/tmp` before Go tests. `tests/failure/supervisor.py:20` now chooses an existing canonical `/private/tmp` or `/tmp`, preserving a short parent for Unix sockets. `tempfile.mkdtemp` still creates a private 0700 child, and the existing ownership, process identity and cleanup checks in the harness remain intact. Conformance, journeys and the scenario fixture use the common selector; affected real temporary allocations in failure tests use it too. Remaining literal `/private/tmp` paths in mock ownership tests are declarative fixtures, while the separate scanner already has a fallback.

The conformance test checks fallback, symlink canonicalization, private mode and the actual allocation call (`tests/conformance/test_harness.py:25`). The fixture-driver test exercises its subprocess wrapper's allocation and cleanup (`tests/failure/test_fixture_driver.py:44`). Import paths for the shared helper are established before use in both the dynamically loaded conformance harness and the script/test entrypoints. The retained focused Linux container run passed three harness tests and independently verified the real `/private/tmp`-absent fallback to a private `/tmp` child; its emulation warning is retained. This supports the fix for the identified failure, not a full hosted workflow pass.

## Direct findings

**Critical: none. Important: none** within the reviewed portability change.

## Evidence and limits

The recorded owned-PostgreSQL Go race run reports 85.53% all-source statement coverage, and the Python tooling suite reports 46 passing tests. The initial negative tests and local permission-related failures are retained with their subsequent scoped passing results. Changed source is limited to the shared selector, its use by local tooling and tests; application, UI, workflow, dependency and performance source remain unchanged. Prior workload and browser records retain their original source scopes. The fresh hosted run remains open until an actual rerun completes; the local focused Linux container is not presented as hosted success. Ruling 18 documents the proposed one-story-commit delivery and exact-lease safeguards; this review does not perform or certify the Git operation.

## Declined to judge

- Earlier whole-branch, reviewer identity and app/security findings: already reviewed; outside this narrow correction.
- Full hosted CI success or later hosted workflow steps: not yet run on the corrected commit.
- Actual provider, manual accessibility, independent handoff, private deployment and standard registry-backed build: not exercised and remain separate open gates.
- Prior performance measurement and continuous RSS: no repeat was requested or claimed for this tooling-only change.

## Verdict

**SPEC: Approved. QUALITY: Approved.** The reported Ubuntu `/private/tmp` allocation failure is addressed with scoped local and emulated Linux evidence, with no direct new Critical or Important finding.

**Ready for branch delivery: Yes**, subject to the controller's stated tree-equivalence and exact-lease delivery checks. Hosted CI and other external release-acceptance gates remain open pending their own evidence.
