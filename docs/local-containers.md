# Local fixture containers

This stack runs CAX, the gateway, four simulated agencies, a synthetic OIDC provider, and PostgreSQL. It makes no ID.me requests. Staging uses [compose.staging.yaml](../deploy/compose.staging.yaml) with separately managed keys, databases, and approved sandbox credentials.

From a fresh checkout, install Docker with Compose, Go, Node 24+, Python 3, and curl, then run:

```sh
git switch feat/enrichment
npm --prefix web ci
npm --prefix agency-web ci
./scripts/compose-local.sh up
```

Open [the local CAX demo](http://cax.localhost:18080). With the default base of 18080, CAX and the gateway use 18080–18081, agencies A–D use 18082–18085, reviewer listeners A–D use 18100–18103 (base + 20–23), and the synthetic sign-in provider uses 18089. Internal TLS and PostgreSQL ports are not published. Published ports bind only to host loopback. Signed metadata retains separate `*.localhost` origins; containers share the CAX container's network namespace so gateway calls, browser redirects, and pairwise agency assertions use those same origins.

The explicit `CAX_LOCAL_CONTAINER=true` setting permits local services to bind container interfaces. Local mode remains mandatory. This setting must never be used as a staging fixture fallback.

To choose another unused range and an independent project:

```sh
export CAX_COMPOSE_BASE_PORT=28080
export CAX_COMPOSE_DIR="$PWD/var-compose-28080"
export CAX_COMPOSE_PROJECT=cax-local-28080
./scripts/compose-local.sh up
```

Keep those variables set for subsequent commands. The directory must be an ignored repository `var-*` directory. Setup refuses partial or unowned directories and port ranges that differ from existing state. Before changing containers, the wrapper also checks that an existing project belongs to the selected state directory. It never stops unrelated containers. `setup` only provisions private local files; `build` prepares images; `status` lists this project's services; `smoke` checks readiness, catalog delivery, and database isolation.

## Operator actions

Internal TLS remains private. Run the operator CLI inside this stack:

```sh
./scripts/compose-local.sh operator --agency agency-b enroll --person person-a --state active
./scripts/compose-local.sh operator --agency agency-a review --request-id REQUEST_ID --decision approve --expected-version VERSION --idempotency-key STABLE_RETRY_KEY --operator demo-reviewer
./scripts/compose-local.sh operator --agency agency-a inspect --person person-a
# Use grant.version from inspect; keep the same version/key only for an exact retry.
./scripts/compose-local.sh operator --agency agency-a grant --person person-a --state revoked --expected-version GRANT_VERSION --idempotency-key STABLE_GRANT_RETRY_KEY --operator demo-reviewer
```

Grant decisions require `grant.version` from `inspect` and their own stable retry key; suspend/resume/keep never extend expiry, and expired/revoked access requires a new approved request. Review decisions require the current version shown in the agency reviewer queue and a stable 16–128 character idempotency key; reuse both for an exact retry. `--operator` is an agency audit label, not an identity selector. The authenticated operator service principal and any applicant-account mapping remain agency-owned.

`--person` accepts only the two local synthetic identities, `person-a` and `person-b`. A fresh account otherwise starts unconnected. Selecting a tile or bundle creates no grant. Existing grants change through explicit agency operator operations; repeated enrollment never replaces one.

The setup also writes a private executable at `$CAX_COMPOSE_DIR/democtl` that forwards arguments to the operator container for that exact project. Existing browser tests can use it with installed Google Chrome, without publishing an operator endpoint:

```sh
set -a
source "$CAX_COMPOSE_DIR/local.env"
set +a
PLAYWRIGHT_CHANNEL=chrome CAX_FULLSTACK=1 CAX_DEMOCTL="$CAX_COMPOSE_DIR/democtl" npm --prefix web run test:e2e -- --config playwright.fullstack.config.ts --project local-fullstack-chrome --workers 1 --output test-results/fullstack-compose
```

Each application receives only its own role key directory, public CA/config signer, and required environment. CAX receives no database, operator, or upstream-provider secret. Each agency receives only its own PostgreSQL role and operator token. Gateway receives agency-specific derivation roots. The local operator tool receives only its operator keys and the two derivation roots needed by `--person`, without gateway signing or decryption keys. Private state and env files have restrictive modes; they are excluded from Git and Docker build contexts. Do not print `docker compose config` or dump container environments, because resolved environment includes local credentials; the wrapper validates with `config --quiet`.

The PostgreSQL image is pinned by digest. The app Dockerfile pins its build and runtime images. Its database has distinct agency roles and databases with cross-database connections revoked. PostgreSQL uses a project-specific named volume. Database init SQL and random credentials stay in private state and are never embedded in an image.

## Stop and remove

```sh
./scripts/compose-local.sh down
```

This stops only this project's containers and preserves database records and private keys. Sessions are process-local, so sign in again after restart. Signed local metadata expires within 24 hours; create fresh state when it expires.

For an explicit complete reset of this project's synthetic records and private files:

```sh
./scripts/compose-local.sh destroy
```

`destroy` removes this project's database volume and managed state directory. It does not remove shared image caches or unrelated containers and volumes. Keep private state until any evidence you need has been captured, then destroy it.
