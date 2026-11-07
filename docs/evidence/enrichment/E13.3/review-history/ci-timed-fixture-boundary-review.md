# Timed-grant fixture destination binding — narrow review

Reviewed `8669eda20ab63655969e4658801118f4828ffcf2..a6853d79a659cd566fb4f1016e79d649b20d41e3`, the complete review package, correction report, modified test and retained targeted evidence. Scope is the fixture-destination finding and direct new breakage only; the original event barrier and prior branch reviews are not reopened. No suite, browser, provider, checkout, index or branch operation was rerun or modified.

## Disposition: ADDRESSED

Before browser navigation or observer calls, `web/e2e/timed-grants.spec.ts:20` checks canonical, owned fixture paths and reads private local/database assignments as data rather than evaluating shell. It verifies the signed local fixture with `devsetup --inspect-local`, then compares portal, agency-A public and reviewer origins to that manifest (`:29`–`:37`). The metrics origin comes from the signed agency internal URL, while the loopback DSN must exactly match the owned project's private `database.env`. A mismatch fails before the closures for database and metrics observations are invoked. This addresses the previously reported mixed-project browser and observer target gap.

The existing timed case now performs seven negative self-checks before navigation (`:50`–`:57`), covering alternate portal/reviewer/agency ports, database, signer, keys and config. The retained instrumented pre-self-check regression reports seven rejected substitutions, and the final-source native test reports 1/1 passing with the valid fixture and embedded negative checks. The same single deliberate confirmations, event barrier, scheduled grant duration and negative authorization checks remain. Source inspection confirms no `psql` or `curl` invocation is made during guard validation itself.

## Direct findings

**Critical: none. Important: none** within this narrow fixture-boundary correction.

## Evidence qualification

The retained private traffic-probe driver writes a marker through `$CAX_GUARD_PROBE`, but the actual `psql` and `curl` child environments in the observer (`web/e2e/timed-grants.spec.ts:38`–`:41`) do not pass that variable. Consequently, the marker's absence alone is not a reliable independent proof that those executables were never invoked; the source-level control flow above supplies that conclusion for this guard. The pre-self-check instrumented run and final always-on negative run are separately identified by their source fingerprints, and the intermediate run with uncertain loaded bytes is honestly historical. The observed 1/1 final native result and verified owned cleanup remain scoped to the synthetic fixture.

The sole code/build/test input delta from `8330da2` is the timed browser spec. Prior application workload, UI and artifact-only Compose results keep their measured scope; no repeat is claimed. The precise cause of the earlier hosted missing heading remains unproved, and the standard registry-backed build remains unverified.

## Declined to judge

- Original event barrier and previous branch findings: already reviewed and outside this narrowly scoped correction.
- Cause of hosted timed-journey failure, complete hosted CI and later stages: no relevant hosted HTTP trace or corrected full hosted run is available.
- Actual provider, two-account/certificate, manual accessibility, independent handoff and private deployment: not exercised and remain open.
- Production workload and UI behavior: no runtime or production UI change in this correction, and no new measurement is claimed.

## Verdict

**SPEC: Approved. QUALITY: Approved** for the fixture-binding correction, with the traffic-probe evidence limitation above. No direct new Critical or Important finding.

**Ready for branch delivery: Yes**, subject to the controller's stated backup, tree-equivalence and exact-lease checks. Hosted CI and other external acceptance gates remain open.
