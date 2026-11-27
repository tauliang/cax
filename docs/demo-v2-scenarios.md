# Versioned local scenarios

These commands operate on explicitly owned local state. Every scenario requires a purpose-bound signed project marker, the operator mTLS identity and the selected agency's operator token. The internal agency handler is absent from citizen routes and rejects staging. Ordinary fixture enrollment and scenario enrollment are denied for actual Login.gov profiles.

| Name | Explicit actions | Scope |
| --- | --- | --- |
| `five-bundle-consent@1` | `prepare-fixture --person person-a` (or `person-b`) | Creates only a known fixture account in the selected agency, initially unconnected. Consent and applicant requests still use the browser. |
| `governance@1` | `approve`, `deny`, `request_information` | Existing owned request, current version and stable idempotency key; same agency reviewer decision engine. |
| `timed-grants@1` | `advance --seconds 601`; `advance --seconds 0` restores | Fixture agency business-clock offset, bounded to 0–86400 seconds. Security time, signatures, leases, provider claims and system time stay unchanged. |
| `stronger-fixture@1` | `select --fixture-issuer http://127.0.0.1:PORT/synthetic` | Acknowledges the exact signed synthetic issuer; select the labeled scenario in that issuer's UI. No claim upgrade of an existing session. |
| `events@1` | `hold`, `replay`, `restore` | Selected agency delivery transport; hold returns failure, replay sends the identical signed event within the original deadline. Injected counters are separate from actual CAX acknowledgements. |
| `partial-failure@1` | `fail`, `restore` | Selected fixture agency federation endpoint returns 503; other agencies continue. |

`plan`/`dry-run` and `inspect`/`status` return fixed sanitized fields, without subjects, tokens, evidence or credentials. Applying a scenario requires the separate `apply` verb. These controls are process-local; stopping the service clears its injected clock and transport faults, while persisted agency decisions remain in its database.

## Unattended fixture exercise

Run from the repository with PostgreSQL tools, Go, Node, Docker and a Playwright browser installed. Choose unused port ranges and new canonical roots; `/private/tmp` avoids the macOS `/tmp` symlink. Both commands create new keys and credentials, build private binaries and both UIs before serving, exercise the six scenarios in a browser, prove unrelated process/volume sentinels unchanged, stop owned resources and explicitly destroy their synthetic project. Evidence stays in a separate private directory. No provider requests or human MFA occur.

```sh
PLAYWRIGHT_CHANNEL=chrome python3 scripts/scenario-fixture.py \
  --mode native --root /private/tmp/cax-scenario-native \
  --project cax-scenario-native --base 55080 --pgport 59439 \
  --evidence /private/tmp/cax-scenario-native-evidence --exercise-reset

PLAYWRIGHT_CHANNEL=chrome python3 scripts/scenario-fixture.py \
  --mode compose --root "$PWD/var-scenario-compose" \
  --project cax-scenario-compose --base 57080 \
  --evidence /private/tmp/cax-scenario-compose-evidence \
  --fixture-artifacts --exercise-reset
```

The explicit `--fixture-artifacts` option builds current-source Linux binaries for Docker's reported architecture and both UIs in private state, then uses a default-deny artifact-only context and a nonroot scratch image. It is restricted to verified local fixtures, records toolchain/artifact hashes, and never includes configuration, credentials or source. Internal mTLS uses mounted pinned roots; the fixture upstream uses local HTTP, so this mode does not need a system CA bundle. It cannot be used for actual providers or staging. Omit the option to use the standard pinned multi-stage Dockerfile. The recorded standard build was blocked fetching registry metadata; its digest validity and successful build remain unverified.

## Interactive native operations

```sh
CAX_LOCAL_DIR=/private/tmp/cax-scenario-manual \
CAX_LOCAL_BASE_PORT=55080 CAX_PG_PORT=59439 \
CAX_PROVIDER=synthetic CAX_SYNTHETIC_PROFILE=synthetic-validated-v1 \
CAX_SCENARIO_PROJECT=cax-scenario-manual bash scripts/dev.sh
```

Keep the launcher in the foreground. In another terminal:

```sh
/private/tmp/cax-scenario-manual/democtl --agency agency-a scenario dry-run --name governance@1
/private/tmp/cax-scenario-manual/democtl --agency agency-a scenario inspect
/private/tmp/cax-scenario-manual/democtl --agency agency-a scenario apply \
  --name events@1 --action hold
/private/tmp/cax-scenario-manual/democtl --agency agency-a scenario apply \
  --name events@1 --action restore
```

For an approval, use the existing applicant request ID and current version, `--name governance@1 --action approve --request-id REQUEST --expected-version VERSION --idempotency-key STABLE_KEY`. Optional `--starts-at`, `--expires-at` and `--review-due-at` use UTC Z timestamps. Never derive a real subject from email. The wrapper loads only operator configuration and credentials, not provider keys or database DSNs. `CAX_DEMOCTL` selects this owned wrapper for browser suites; shared `bin/democtl` is not rebuilt.

Ctrl-C stops only the acquired children and foreground PostgreSQL. Existing signed state, keys, database and credentials are preserved by ordinary startup. A second launcher refuses a running or unresolved database before building. Unknown roots and symlinks are rejected. The local reset command is explicit and authenticated:

```sh
python3 scripts/scenario-local.py inspect --root /private/tmp/cax-scenario-manual
python3 scripts/scenario-local.py destroy --root /private/tmp/cax-scenario-manual \
  --confirm cax-scenario-manual
```

`reset` and `destroy` have the same destructive effect: remove this stopped synthetic project's entire private root, including its database and keys. There is no implicit reset, actual-provider reset or unknown-project adoption. Running projects, wrong confirmations and unresolved ownership are refused and retained.

## Compose operations and legacy migration

Set `CAX_COMPOSE_DIR="$PWD/var-scenario-compose"`, `CAX_COMPOSE_PROJECT=cax-scenario-compose` and `CAX_COMPOSE_BASE_PORT=57080`. `bash scripts/compose-local.sh up --fixture-artifacts` creates a managed project. `plan`, `inspect`, `status` and `config` are sanitized; `config` exposes topology only. Use the generated private `democtl` wrapper for operator commands. `down` now stops containers and preserves all state; `destroy --confirm cax-scenario-compose` removes verified stopped containers, one-offs, network, volume, project images and root. The shared PostgreSQL image is never removed. Any foreign resource, bind mount, volume user, label/ID mismatch or unknown image prevents destruction.

Unsigned pre-T14 `.compose-ready` state is deliberately not adopted. Ordinary managed `up` gives guidance to use explicit `legacy-inspect`, `legacy-up` or `legacy-stop`. These commands independently verify signed local fixture metadata and exact legacy project/resources/mounts; they preserve database volumes and keys, do not create a scenario marker, and offer no reset/destroy authority. `legacy-up --fixture-artifacts` is a build-only fixture exception using the same verification; it builds current code and enables ordinary compatible application migrations. It does not enable scenarios or adopt resources. A managed marker prevents using the legacy path. The reserved T01 legacy project's actual populated-volume upgrade proof belongs to T15 and was not run for this story.

## Human-assisted actual Login.gov profile

Only a human/root operator may run this against an already registered, signed private profile. The script neither reads a settings file nor provisions provider accounts, guesses subjects, changes provider keys or automates a browser/MFA. Stop the existing launcher first; select its verified canonical root and ports.

```sh
python3 scripts/scenario-real.py --root /ABSOLUTE/EXISTING/PRIVATE/ROOT \
  --project EXPLICIT_PROJECT --base UNUSED_BASE --pgport OWNED_PG_PORT \
  --evidence /ABSOLUTE/SEPARATE/NEW/actual-observations.json \
  --allow-local-agency-controls
```

The script requires the registered Login.gov sandbox private-key-JWT/certificate metadata. It starts the existing profile with private build outputs, displays the login URL and waits for human sign-in/MFA. Evidence begins **pending** and is never automatically marked passed. Only explicit agency decisions on already owned requests and event delivery faults are allowed. Fixture enrollment/identity, assurance/issuer selection, business-clock and partial-agency controls are rejected. Token/TLS/claim validation, provider account state and cryptographic time retain their normal rules.

For E11.1.LG01, add `--claim-report` to the same command. After the first
successfully verified callback, the gateway writes `logingov-claim-presence.json`
in a fresh private directory inside the run root. The output contains only
allowlisted claim names with JSON types (or `absent`) and two booleans for CAX's
assurance and freshness mapping. It contains no claim values, identifiers, or
tokens. The option is disabled by default and cannot run with staging, a
fixture, or another provider. Record the registered profile and successful
human return separately; no file means the observation has not been recorded.

Record human login/MFA, explicit owned request/reviewer decision, actual control rejection, logout/relogin and an independently authorized second user's isolation in separate evidence. Only one actual account is currently available, so the second-account gate remains open. The implementation and synthetic runs do not satisfy these actual-provider gates. See [criterion evidence](evidence/enrichment/E13.2.md).

After the browser returns from MFA, select **Retirement Services Demo** in
**Explore services**, then choose **Allow selected status checks**. In **My
Services**, choose **Request access to Retirement Services Demo** and **Confirm
request access**. Record the pending status. The owning agency reviewer uses
its separate reviewer origin to approve the synthetic request; the applicant
then refreshes status and confirms launch. Keep any private references in the
owned test directory and publish only the sanitized outcomes. The
[signed-out real sandbox record](evidence/enrichment/E13.2/pr60-real-prelogin.md)
does not cover these signed-in steps.

### Real citizen reviewer denial (E9.1.LG02)

Run the headed test from the repository with the owning reviewer credential
file in private local state. The browser creates a pending synthetic Retirement
Services Demo request after sign-in. To reuse an owned pending request, set
`CAX_LIVE_REVIEW_REQUEST_ID` privately before running the test. The
reviewer control reads the request and grant state in its own HTTP context.
The participant signs in to Login.gov and completes MFA in the test browser.
The test then attempts every privileged reviewer operation from that citizen
browser with copied CAX cookies, agency-local references and forged role and
CSRF headers. It expects a minimal 401 response and checks the owning
reviewer's request and grant state again. Traces, screenshots and video are
disabled. Keep the test inputs and raw browser state out of evidence.

```sh
CAX_LIVE_LOGINGOV=1 CAX_LIVE_LOGINGOV_REVIEWER=1 \
CAX_FULLSTACK_URL=http://cax.localhost:18080 \
LOGIN_GOV_CLIENT_ID="$REGISTERED_CLIENT_ID" \
CAX_LIVE_REVIEWER_CREDENTIAL_FILE="$OWNED_REVIEWER_CREDENTIAL_FILE" \
web/node_modules/.bin/playwright test --config web/playwright.logingov-sandbox.config.ts \
  --headed --grep 'human-assisted citizen'
```

The unattended Login.gov-profile fixture runs the same complete route matrix.
Only the headed run with a real participant can close E9.1.LG02.

For the scheduled grant exercise, also set `CAX_LIVE_LOGINGOV_TIMED=1` and let the test create its own retirement request. The owning reviewer approves a short UTC schedule. The test checks access before, during and after the grant window.

For the [live agency assurance exercise](evidence/enrichment/E11.1-logingov-policy-outcomes.md), use an isolated signed profile with a basic Retirement launch rule, a Health launch rule requiring recent authentication, and a FAFSA launch rule requiring stronger assurance. Set `CAX_LIVE_AUTH_ONLY_POLICY_KEYS` to that profile’s private keys directory so each simulated agency’s reviewer can approve its own test request. Keep the registered Login.gov auth-only profile and use the timed grant option to verify the basic access case in the same session.

### Subscription and agency boundary exercise

Prepare a fresh, owned local signed Login.gov profile with lifecycle delivery
enabled and no existing PostgreSQL state. Start it on the registered callback
using `python3 scripts/logingov-boundary-run.py --mode real --root "$TEST_ROOT" --base 18080 --pgport "$TEST_PG_PORT"`.
The participant signs in and completes MFA in the headed browser. The runner
holds delivery briefly to inspect outbox shapes, and only pauses the retirement
agency child that it started. It resumes that child on test failure or timeout.
Use `--expiry` to sign in again with the same sandbox account and observe the
15 minute idle boundary. Raw browser and database values stay in private test
state or process memory. The tool also supports an explicitly separate fixture
profile for the unattended rehearsal.

The runner also accepts `--case history-cancel`, `--case history-error`,
`--case history-idle`, and `--case late-event`. Use a fresh owned root for each
run. The history cases begin with a populated private dashboard, then check the
signed-out UI and 401 after both Back and Forward. The live idle case waits
15 minutes without renewing the session. Its faster fixture counterpart moves
only the browser clock and explicitly retires the local server session.

The late-event case holds agency delivery, captures one event in memory and
checks that sign-out purges the queued row. After the same person reconnects,
an isolated probe signs the retained payload with the owned agency key and
sends it to the pinned local CAX event listener using mTLS. This models a
delivery that had already left the queue. A current event uses the ordinary
worker and must invalidate its status before the existing cache expires.

### Independent fixture handoff

Start with a clean checkout of the candidate. Install the locked dependencies
with `npm --prefix web ci` and `npm --prefix agency-web ci`. Use the Go version
in `go.mod`, Node 24 or later, PostgreSQL tools and Chrome. Choose unused local
ports and a fresh private root as described above.

```sh
PLAYWRIGHT_CHANNEL=chrome python3 scripts/journeys.py \
  --only 'logingov:real local stack: isolated people' --base-port 59580 --pg-port 59529
```

This native fixture journey checks consent, owned request rediscovery,
approval, launch, revocation, and logout. Use the native unattended fixture
command above on a different empty root to rehearse recovery and stopped
project reset. Confirm readiness, role separation, refusal while the project
is running, refusal with the wrong confirmation, and cleanup of only owned
state. Record the SHA, tool versions, outcomes and any undocumented step.

The implementer rehearsed both commands from clean clone `b4bc4fd` on November
8. The full-stack browser case passed. The native scenario browser check,
running and wrong-confirmation refusals, stopped reset, and unrelated-resource
checks passed with verified cleanup. The independent engineer and the separate
live handoff remain open.
