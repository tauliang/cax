# November 8 Login.gov acceptance results

The registered runs used an owned local CAX candidate and the existing auth-only registration with one authorized account. The participant operated MFA and the agency data was simulated. The original local demo was restored after the exercise.

| Registered case | Result |
| --- | --- |
| Idle expiry | Observed live idle expiry, private API 401 and no old private state on Back or Forward. The repeat sign-in stage did not complete. |
| Hosted cancellation | Pending registered run. Fixture results are linked separately. |
| Correlated callback failure | Pending registered run. Fixture results are linked separately. |
| Late agency delivery | Pending registered run. Fixture results are linked separately. |

The registered idle run used the original history probe. It checked the private API before history traversal and recorded the Back lifecycle sample. The follow-up fixture run checked the settled signed-out UI and private API after both Back and Forward. Subsequent registered cases, when run, use the strengthened probe.

Local verification included the full Go race and PostgreSQL suite at 85.24% statement coverage, the citizen suite with 109 tests and 90.00% statement coverage, and the reviewer suite with 54 tests and 94.28% statement coverage. Both frontends met all four 85% floors. An existing sibling retry timing test failed once, passed ten targeted race repetitions, and passed the complete rerun.

Twelve desktop/mobile browser checks, the three strengthened fixture history cases, fixture delivery and privacy, and the native fixture handoff rehearsal passed. The [privacy evidence](E7.2-logingov-local-privacy.md), [automated accessibility evidence](E13.3-nov8-accessibility.md), and [handoff record](../../demo-v2-scenarios.md#independent-fixture-handoff) give their separate scope.

Second-account isolation, successful stronger verification, registered certificate rotation and deployment validation remain open. The independent human screen-reader and engineer walkthroughs require their own records.
