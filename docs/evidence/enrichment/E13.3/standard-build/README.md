# Bounded standard image build attempt — November 2, 2026

This is the historical attempt. The [November 7 standard Compose run](pr60-92e1d95.md)
passed on a later candidate.

One local standard `deploy/Dockerfile` build was attempted at commit `8330da22b170b8b2243a9b1cf93e3a7bd2226f47` (tree `4b63f3524502de3ee649be828c9fd72379fc77e5`), using `SERVICE=cax` and a unique project/run label and local-only image tag `cax-standard-current-48bf87727a9a:local`. A private 0700 context contained 116 tracked allowlisted production source and build-input files extracted from `git archive` of that commit; each was matched against the current checkout. It contained no private keys, environment files, `node_modules`, built assets or user/legacy state. The [context list](context-files.txt), [input record](inputs.json) and archive SHA-256 record the scope.

```sh
docker build --progress=plain --build-arg SERVICE=cax \
  --build-arg CAX_PROJECT=cax-standard-current-48bf87727a9a \
  --build-arg CAX_RUN_ID=cax-standard-current-48bf87727a9a \
  --tag cax-standard-current-48bf87727a9a:local \
  --file <private-context>/deploy/Dockerfile <private-context>
```

The [single attempt](result.json) was stopped at a 180-second bound. The [build output](build.txt) shows the pinned distroless metadata resolved, while metadata for the pinned Docker Hub Go and Node images remained pending until cancellation. Docker exited 130 and reported context cancellation; the observed log does **not** establish a more specific DNS or registry cause. No source layers were built, no image was tagged, and no image was published. This is a failed/incomplete attempt, not a successful standard image build; the standard registry-backed build remains unverified.

The exact [raw output](build.txt.gz) is retained with [SHA-256](build-sha256.txt); the readable copy only strips trailing whitespace. [Cleanup](cleanup.json) confirms the unique image tag and exact-project containers, volumes and networks were absent, and the private build context was removed after owner, mode and process-reference checks. No shared BuildKit cache was pruned. This result does not alter the successful local fixture-artifacts Compose evidence or any external acceptance status.
