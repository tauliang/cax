# Hosted timed-grant journey — narrow review

Reviewed `8330da22b170b8b2243a9b1cf93e3a7bd2226f47..8669eda20ab63655969e4658801118f4828ffcf2`, the complete 148,955-byte review package, correction report, modified test and its controlled/native/Compose evidence. Scope is the timed-grant test-harness change and direct new breakage; prior application and security findings are not reopened. No suite, browser, provider, checkout, index or branch operation was rerun or changed.

## Disposition

**Event-ordering harness gap: ADDRESSED in the controlled local scope.** The hosted log shows a second-launch heading failure but lacks the relevant HTTP trace; the actual hosted cause is unproved. The retained controlled original-resume interleaving demonstrates an authorized POST followed by event invalidation and a 400 handoff with the same symptom. The changed test drains earlier event work, captures a delivery baseline, executes one reviewer decision and waits for delivery plus an empty outbox before the existing positive launch confirmations (`web/e2e/timed-grants.spec.ts:31`–`:35`, `:64`–`:73`). Controlled held and stalled delivery evidence records no extra launch POST before acknowledgment; the original negative 403/409 checks, grant duration and single explicit launch confirmations remain. The controlled runs precede the isolated `curl --disable` argument; the final-source unforced native run separately passed. This proof does not establish why the hosted run failed, and a successful hosted rerun remains open.

## Direct new finding

### Important — fixture verification does not bind the browser and observer to the verified project

`web/e2e/timed-grants.spec.ts:20`–`:28` inspects an owned signed local fixture, but checks only that the separately supplied portal URL has host `cax.localhost` and a port. It never compares that URL to the verified manifest's `portal_url`; the independently supplied reviewer and agency URLs at `:8`–`:9` are not validated against the verified agency's public and reviewer origins. The database DSN is constrained to loopback but is also not tied to the owned fixture. A mixed environment can therefore pass inspection of a genuine synthetic project while directing `page.goto(portal)` at a different local stack, including a real-provider profile, or `page.goto(reviewer)` at a different or nonlocal origin before filling fixture reviewer credentials (`:42`, `:47`–`:49`). It can also read another local database's aggregate event tables or target a different agency metrics endpoint. This defeats the stated fixture-only boundary and risks unintended provider traffic, disclosure of fixture credentials and misleading barrier evidence.

Before any browser navigation or privileged observation, bind the exact canonical portal, agency and reviewer destinations to the already verified signed manifest and validate the observer's database/metrics ownership against the same owned local project. Reject any mismatch without sending browser or credential traffic. Extend the invalid-fixture regression with valid signed fixture metadata paired with another localhost portal port, foreign reviewer/agency origins and a foreign local database; assert rejection occurs before browser, provider, metrics or database traffic. Keep the guard fail-closed and retain the existing bounded event barrier.

**Critical: none. Other direct new Important findings: none** in this narrow review.

## Evidence and limitations

The recorded current artifact-only local Compose scenario passed its browser case and seven ownership/reset checks, with independently matched source hashes and project cleanup. It does not establish a standard registry-backed multistage build. The separately retained 180-second standard-build attempt was canceled with Go and Node metadata pending; the precise cause remains unknown and no image was published. The seven source-hash scanner false positives and exact compressed provenance are disclosed. The sole code/build/test input change is the timed browser test; earlier six-app workload and UI results retain their measured source scopes.

## Declined to judge

- Actual reason for hosted run 41412027575's missing heading: its relevant HTTP trace was unavailable; the controlled ordering reproduction is not attribution.
- Full hosted CI and later native/browser stages: the recorded hosted run failed before completion; a new run is required.
- Actual provider, two-account/certificate, manual accessibility, independent handoff and private deployment: not exercised and remain open.
- Production launch behavior outside the specific fixture ordering scenario and earlier approved source review: outside this narrow test-harness review.

## Verdict

**SPEC: Changes required. QUALITY: Changes required.** The controlled event-ordering assumption is addressed, but the new observer's fixture guard does not bind the targets it subsequently uses.

**Ready for branch delivery: No**, pending correction and scoped verification of the Important fixture-boundary finding. Hosted and other external acceptance gates remain independently open.
