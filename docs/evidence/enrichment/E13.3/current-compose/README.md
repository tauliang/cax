# Current isolated Compose fixture — November 2, 2026

The current frozen source at `8330da22b170b8b2243a9b1cf93e3a7bd2226f47` (tree `4b63f3524502de3ee649be828c9fd72379fc77e5`) was exercised with a fresh synthetic fixture. The exact command was:

```sh
PLAYWRIGHT_CHANNEL=chrome FORCE_COLOR=0 GOCACHE=/tmp/cax-go-cache \
python3 scripts/scenario-fixture.py --mode compose \
  --root "/Users/tau/Documents/ChatGPT/Enterprise/cax/var-current-compose-952fab1d31e8" \
  --project cax-current-compose-952fab1d31e8 --base 57080 \
  --evidence /private/tmp/cax-current-compose-si12a1pB/evidence \
  --fixture-artifacts --exercise-reset
```

`NO_COLOR` was unset. The unique project was checked for existing project-labeled containers, volumes and networks before starting. The root was new and the evidence staging parent was private; both have since been removed. The local pinned `postgres:17@sha256:d74eeac9a635390a49bc21bd49fccd973de707e2a53a76ac49b552b8712ec46f` image was already available for linux/arm64. This run used the explicit artifact-only local fixture build, not the standard registry-backed multistage build.

The [browser scenario](browser.txt) passed 1/1 with no failed tests. It exercises named synthetic scenario ownership, reviewer lifecycle, clock separation and isolated recovery. [Provenance](provenance.json) records seven passing checks: running reset refused; unknown project volume refused; browser passed; wrong confirmation refused; explicit stopped reset succeeded; shared UI output bytes and mtimes unchanged; unrelated owned sentinel process and volume unchanged. Harness cleanup reported `cleanup_complete: true` and no cleanup errors. [Post-reset checks](post-reset-check.json) found no containers, volumes, networks or fixture images labeled for this exact project and confirmed its root was absent. The [private staging cleanup](staging-cleanup.txt) verified its ownership, mode and absence of process references before removal. No actual provider, user stack, legacy project, shared keys or shared assets were changed.

The scenario recorded 316 source hashes; each was independently matched to the `8330da2` checkout at the time of the run. The separate [322-input fingerprint before](source-fingerprint-before.json) and [after](source-fingerprint-after.json) both equal `b6ec3d2c5772f550bc86ed225419e03b5729491f4c2e8a38a8dd2757f925975c`; the [326-input fingerprint](source-fingerprint-metadata.json), including the unchanged four mapping JSONs, is `278537527601684c1dbe2f2eee08647de45c1a1a13d98b8e28e7e08a49512dae`. Provenance records the exact SHA-256 of each local linux/arm64 binary, build context and UI asset. Those cross-compiled Compose binaries are not asserted byte-identical to the earlier native performance binaries; the earlier workload retains its original scope. The scratch fixture image declares a non-root user; local Compose applies its configured runtime UID/GID, read-only root filesystem and dropped capabilities.

Exact raw logs are preserved in adjacent deterministic `.gz` files with [SHA-256s](raw-log-sha256.json); readable copies normalize trailing whitespace only. The exact [raw provenance](provenance-raw.json.gz) retains the full scenario source-hash map. The [initial scan disposition](scanner-initial.txt) records seven verified source-hash false positives; the pinned candidate scanner passed after only that map was omitted from the readable copy. No scanner rule or scope was changed.

A [separate bounded standard image build attempt](../standard-build/README.md) did not complete while Docker Hub Go and Node metadata remained pending; no image was produced. This is local synthetic fixture evidence for the current runtime. It does not prove a successful standard registry-backed image build, hosted deployment, real-provider behavior, independent accessibility review or human handoff.

The subsequent candidate changes only the timed-grant browser test; application, dependency and UI asset inputs remain identical to this tested runtime. Its newer full code/test fingerprints are recorded in the [timed-journey evidence](../ci-timed-journey/README.md); the fingerprints above retain their original whole-inventory scope.
