# Verification evidence — October 31, 2026

**Current hosted result:** [run 41418166787](https://github.com/tauliang/cax/actions/runs/41418166787) passed every workflow step on `956798e`; a later run failed the timed journey, and the latest [run 41427131920](https://github.com/tauliang/cax/actions/runs/41427131920) timed out in reviewer multi-tab on `58e3565` before reaching timed. The [scoped evidence](evidence/enrichment/E13.3.md) records each outcome, the local test-only correction, pending rerun and unverified standard registry build. Older hosted/billing statements below describe their historical dates.

Branch: `feat/mvp`. This report covers the local synthetic implementation. No
real ID.me application credentials, authorized accounts, or private staging
environment were available. Those acceptance items remain open.

## Executed checks

| Check | Observed result |
|---|---|
| `go test -race -coverprofile=... ./...` | all packages passed; aggregate above88% statements, including generated types and command code; exact final profile is in the evidence directory |
| Hosted GitHub Actions | not started: account payment/spending restriction; [failure annotation](https://github.com/tauliang/cax/actions/runs/41219859362) |
| `npm --prefix web run test:coverage` |43 tests;93.33% statements,90.15% branches,95.72% functions,98.67% lines |
| TypeScript typecheck and static build | passed; deterministic precompressed asset variants generated |
| Desktop/mobile browser fixture suite |4 passed; separate fullstack cases intentionally gated in this command |
| Native fullstack browser suite |2 passed using actual local OIDC, HTTP, mTLS, PostgreSQL/OPA and operator CLI |
| Container fullstack browser suite |2 passed using isolated Compose project and private operator tools container |
| OpenAPI Go/TypeScript generation | passes; generated artifacts reproducible |
| Go vet/module verification | passed |
| npm audit | zero vulnerabilities |
| govulncheck with Go1.26.10 | zero reachable vulnerabilities; one unused module advisory is not reachable by this code |
| gitleaks8.30.1 redacted source scan | no leaks found |
| Actual role environment inspection | gateway has provider secrets only; CAX has no provider/operator/DB secrets; each agency has only its own DSN/token |
| Docker builds/runtime permissions | five role images built; local loopback ingress, unpublished internal TLS/DB, separate keys/environments and SQL isolation verified |

Backend per-package coverage ranges from85.0% for the CAX command to100% for
configuration/transient state. Generated enum validation methods are included
in the aggregate denominator even when not called. Frontend generated types
contain no executable logic and are excluded from its runtime denominator;
the handwritten entrypoint remains included.

## Integration journeys

The fullstack suites use no mocked HTTP responses. They exercise public catalog,
cancelled sign-in, PKCE redirect parameters, two distinct browser sessions,
explicit consent, mixed agency state, cross-person read/cancel404, durable request
creation, cancellation and a separately confirmed new request, operator approval,
manual refresh, successful launch at both agencies, cached-active status followed
by revocation403, denial of existing agency resources, coordinated local logout,
and same-browser reuse without inherited permissions or web storage.

The final journey additionally verifies logout/new-login rediscovery of an
agency-owned pending request after explicit service reconnection. Exact browser
commands are in the README and container guide. Test traces stay disabled;
failure screenshots use synthetic records only.

Automation covers keyboard controls and axe serious/critical checks at desktop
and mobile widths. It does **not** establish a completed human screen-reader or
touch-device walkthrough, nor formal WCAG certification.

## Independent review

A separate review inspected the entire implementation and reproduced defects
before fixes. Regression tests now cover:

1. Closing-state logout/replacement preserves the revocation retry handle and
   immediately disables other private operations after failed gateway revocation.
2. Agency introspection cannot extend parent idle expiry; singleton CAX startup
   resets old contexts/transactions before new sign-in becomes ready.
3. Signed metadata rejects shared public cookie hostnames, including port/case
   variants.
4. Native/container launchers inject role-specific environments.
5. Terminal request history does not block a newly confirmed access request;
   unknown-outcome retries keep their original key.
6. Status validity and browser idle deadlines remove stale actions/private state
   locally without background polling.
7. A retired process reset cannot clear a newer process's roots. Retired IDs are
   bounded without TTL resurrection; capacity exhaustion fails closed, while
   current-instance retries remain idempotent.

Fresh independent review: **PASS, no remaining important finding**. Targeted
race regressions for reset and operator inspection also passed. The review is
local engineering evidence, not production authorization or external audit.

## Remaining release gates

- Confirm the actual partner profile and execute real sandbox login/cancel/error,
  claim/freshness mapping, two-account ownership, and sanitized provider capture.
- Complete a human screen-reader walkthrough and deployed canary/telemetry/ingress
  inspection. Source/API/browser checks do not replace heap or deployed log review.
- Provision participant-limited staging, real credentials/certificates/signed
  config, controlled rollover/rollback and scheduled shutdown; perform a human
  engineer handoff from a fresh environment.
- Restore GitHub Actions account billing/spending eligibility, then rerun the
  hosted workflow. No job step ran, and no billing setting was changed.

All remaining criteria stay visible in [acceptance](acceptance.md). No unavailable
provider behavior or unperformed private staging exercise is marked verified.

## PR #38 follow-up audit

A fresh clone of `feat/mvp` at `aff992a72042f04dd57fe5869e4b9d5187036ff7`
was checked on October 31, 2026 (macOS arm64, Go 1.26.10, Node 25.6.1,
installed Google Chrome). All 28 story criterion lists match their GitHub issue
bodies. See the [story-by-story audit](pr38-audit.md).

The audit reproduced acceptance of oversized discovery, token, and JWKS responses
with three failing HTTP tests, then added a 64 KiB adapter response bound. The
regressions now pass; a separate boundary test accepts exactly 64 KiB and rejects
the next byte. No real ID.me call was made.

| Fresh check | Result |
|---|---|
| `go test -race -coverprofile=coverage/go.out ./...` and coverage checker | All packages pass; **3301/3731 statements (88.47%)**, including generated/command source |
| `npm --prefix web run test:coverage` | **43 pass**; statements 93.33%, branches 90.15%, functions 95.72%, lines 98.67% |
| `make generate build audit` | Pass; generated Go/TypeScript files unchanged; builds, module verification, vet, npm audit, govulncheck and redacted gitleaks scan pass |
| `PLAYWRIGHT_CHANNEL=chrome npm --prefix web run test:e2e` | **4 pass** at desktop/mobile widths, including keyboard/axe; 4 full-stack project instances intentionally skip here and run separately |
| Latest pre-audit hosted run [41226419090](https://github.com/tauliang/cax/actions/runs/41226419090) | Failed before startup: payment/spending eligibility; annotation confirmed through GitHub API |

Govulncheck reports zero reachable vulnerabilities and one advisory in a required
module whose vulnerable code is not called. Frontend source was unchanged by the
fix, so its coverage/browser checks were not repeated after the Go-only edit.
The two original native full-stack journeys also passed before the fix; the
rebuilt-stack results are recorded below. Earlier Docker builds and 10-minute
workloads were not rerun during this follow-up.

Final rebuilt native stack: **2/2 full-stack browser journeys pass** with fresh
synthetic PostgreSQL state, real HTTP/OIDC, mTLS, OPA, operator transitions,
cross-person isolation, pending-request rediscovery, revocation, and logout.
`CAX_LOCAL_DIR=var-pr38-final`, base port 28080, and PostgreSQL port 55439 kept
this run separate from other demos. The stack was stopped after verification.

Independent follow-up review found **no actionable findings** in the provider
response-limit implementation, tests, and audit report; the reviewer also ran
`go test -race ./internal/idme` successfully. Formatting, whitespace and generated
contract drift checks passed. The 21 external criteria remain open.

## Login.gov basic-sign-in increment — October 31, 2026

Implemented in the same PR/`feat/mvp` branch after `fae4e85`; the final commit is
identifiable by its Login.gov integration message. Protocol/code completion is
local evidence, not a claim that the user's real Login.gov application has been
configured or exercised. No live ID.me work was performed.

| Check | Observed result |
|---|---|
| Full Go race/coverage suite, including commands and generated source | All packages pass; **3575/4045 statements, 88.38%** |
| New Login.gov adapter package | **90.1%** statement coverage |
| Frontend coverage | **44 tests pass**; statements **93.35%**, branches **90.23%**, functions **95.72%**, lines **98.68%** |
| Desktop/mobile keyboard/axe/shared-device browser fixtures | **4 pass**; separately gated full-stack tests intentionally skip in this command |
| Native Login.gov-profile stack | **2 pass**, real local OIDC/private-key JWT HTTP, mTLS, PostgreSQL/OPA and operator operations |
| Native legacy ID.me-profile stack | **2 pass**, compatibility regression of the same complete agency journeys |
| Actual Login.gov-profile Compose stack | All role images build; readiness and two-way PostgreSQL role isolation pass; **2 browser journeys pass** |
| Build and source-security audit | Go/frontend build, module verification, vet, npm audit, govulncheck and redacted gitleaks pass |
| Generated API contracts / formatting | Regenerated Go/TypeScript types; gofmt, shell syntax and whitespace checks pass |

The Login.gov fixture validates actual RS256 client assertion signatures,
issuer/subject/token audience/JTI/expiry with the client's public key. The
production adapter is exercised against real local discovery/JWKS/token HTTP,
including provider signing-key rollover, altered claims, code/access-token hash
mismatch, untrusted endpoint, oversized/chunked responses, malformed trailing
JSON, wrong signing keys/algorithms and safe exchange failure.

Independent whole-change review reported two P2 findings. Both were reproduced
and fixed with regression tests: real-mode startup now binds the private key to
a signed, matching, unexpired public certificate before discovery; special-file
key paths are rejected before a potentially blocking open and descriptor
validation uses `O_NOFOLLOW|O_NONBLOCK`. The complete Go race suite passes after
those fixes. The reviewer did not re-review the fixes; regression tests and the
full suite provide the follow-up evidence.

No other actionable finding or deferred minor was reported. Real sandbox
registration/login, actual certificate retirement, hosted CI, human accessibility
and aggregate coverage were outside the reviewer's independent judgment; the
local aggregate coverage was run and measured separately as shown above.

Implementation decisions: one deployment selects one provider; no cross-provider
account linking; configurable scopes/ACR remain constrained to basic sign-in;
the existing synthetic provider has a separate private-key JWT mode; real
certificate registration remains a live gate; one implementation commit updates
the user-requested shared branch. These choices avoid silently migrating grants
or inflating authentication assurance. The initial plan's separate-PR and
intermediate-commit suggestions were superseded by the user's explicit request.

The [Login.gov ledger](logingov-acceptance.md) reviews all 28 original stories and
keeps actual Login.gov acceptance, certificate rotation, screen-reader/staging/
handoff work and hosted billing eligibility open. Original ID.me story criteria
remain unchanged. No new 10-minute workload or private staging exercise is
claimed. Govulncheck still reports one unused-module advisory but zero reachable
vulnerabilities; npm reports zero vulnerabilities.

## Real Login.gov sandbox verification — October 31, 2026

The user supplied their sandbox client ID and local certificate/key paths; those
values were set only in the ignored local settings file. Key/certificate matching
and validity checks passed. The user then registered the local callback and
completed credentials/MFA in the browser.

The first real startup reproduced an issuer mismatch: public discovery reports
`https://idp.int.identitysandbox.gov/` with a trailing slash. A captured public
metadata fixture and a failing regression test established the mismatch before
correcting the strict pin, sample and runbook. No issuer-validation bypass or
insecure discovery override was added. Fresh signed local state was generated.

New opt-in Playwright suite (`test:e2e:logingov-sandbox`): **4/4 pass** against the
real Login.gov sandbox. It verifies public/private-session boundaries, exact
registered authorization parameters, wrong-state/inactive callback rejection,
and the actual branded provider sign-in page, cancellation and callback replay.
It does not enter credentials or automate MFA and retains no auth traces/video/
screenshots. Normal browser/CI runs exclude it.

Separately, the user completed real sign-in/MFA in the in-app browser. The return
to CAX `/my-services` showed an authenticated session and no preselected services,
proving signed client authentication and ID-token validation completed. The
subsequent human-assisted browser journey passed explicit consent, both simulated
agency status queries, a simulated access request, cancellation and local logout
clearing selections. No provider subjects, tokens, credential values or real
identity screenshots are included in repository evidence. A signed-out public
CAX screenshot remains only in ignored local settings for user review.

Fresh regressions pass: full Go race suite and **88.38%** aggregate statement
coverage, frontend **44 tests** with all four coverage measures above 90%, and
**4 desktop/mobile browser fixture checks**. See the sanitized
[live evidence](evidence/2026-10-31/logingov-live-prelogin.json). Actual
repeat-login continuity, a second real sandbox account, key retirement, human
screen-reader review and private staging remain open. ID.me was not contacted.

## Integrated enrichment verification

The [169-row criterion index](superpowers/plans/2026-10-31-demo-v2-requirements.csv)
links each criterion to its story and evidence status. The
[enrichment acceptance map](enrichment-acceptance.md) records the distinction
between local fixtures and actual provider, independent human, hosted CI and
private deployment evidence. Do not promote a combined criterion when one of
its required parts is missing.

`python3 scripts/journeys.py` creates a separate private local fixture for each
mutation-bearing native journey, with distinct groups for the reviewer, timed
grants, synthetic verification and event suites. It stops only processes it
started and retains private state for diagnosis. Its `--only` option selects a
subset for debugging; a subset is not a full-suite pass. The legacy-v3 journey
requires a separately owned populated fixture. The local route-mock desktop and
mobile suites and the opt-in human-operated Login.gov procedure are separate.
Browser traces, screenshots and videos are disabled in these journeys; do not
publish private fixture directories or browser error artifacts.

For local fixture performance, `go run ./tests/performance` uses loopback-only
origins, synthetic session cookies and catalog bundle selections. Use the
`--setup-only` check first, then a fresh fixture and the default ten-minute warm
phase; `--uncached-duration` is an additional phase. `scripts/performance-governance.py`
checks signed local fixture metadata before exercising synthetic agency grant
operations. Its counts and the workload JSON are aggregate measurements, not
real people or live-provider evidence. Sampled process RSS is not continuous peak
RSS; database, provider, browser/load tool and other host processes must be
reported separately. A successful local workflow does not establish hosted CI.

For the expanded workload counters, start a fresh signed local fixture with
`CAX_PERFORMANCE_METRICS=true` and lifecycle events enabled (for the native
launcher, `CAX_SCENARIO_PROJECT` enables that local profile). Pass the signed
CAX internal HTTPS origin with `--metrics-origin` and that owned fixture's
private keys directory with `--metrics-keys-dir`. CAX refuses this opt-in for
staging or a non-loopback upstream issuer. The endpoint exists only on the
internal mTLS listener and requires the local operator certificate; it is not
on the citizen origin. It reports only public service labels and aggregate
cache hits, cache misses, singleflight fetch executions and attempted agency
status HTTP calls. A lookup retry can increase these counts without producing a
separate browser response; they are not counts of people. Phase snapshots bracket
the load and drain, and the report retains the actual before/after values.

Measured runs require these metrics by default. `--allow-unmeasured-metrics` is
an explicit incomplete experiment mode for short fixture checks; it is labeled in
the report and the strict release validator rejects it. `--setup-only` does not
require the metrics endpoint because it does not claim a workload result.

For a reproducible native fixture run, choose a **new** private canonical
`run_dir`, an unused local base port and PostgreSQL port, then start the owned
fixture with `CAX_LOCAL_DIR="$run_dir/fixture"`, `CAX_LOCAL_BASE_PORT` and
`CAX_PG_PORT` set, plus `CAX_PROVIDER=logingov`,
`CAX_SCENARIO_PROJECT=performance` and `CAX_PERFORMANCE_METRICS=true`, then run
`bash scripts/dev.sh` in its own terminal. The fixture must report ready before
starting load. Its CAX internal metrics port is
base port plus 1360. For example, with a fresh fixture on base 41080, first use
the fixture's private operator wrapper to seed the four synthetic active grants,
then record application PIDs and a process-boundary metadata file:

```sh
for a in a b c d; do "$run_dir/fixture/democtl" --agency "agency-$a" enroll --person person-a --state active; done
python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); app={"cax","gateway","agency-a","agency-b","agency-c","agency-d"}; print(json.dumps({"environment":{"app_processes":{p["name"]:p["pid"] for p in d["processes"] if p["name"] in app},"excluded_processes":{p["name"]:p["pid"] for p in d["processes"] if p["name"] in {"postgres","fixture-idp"}}}}))' "$run_dir/fixture/ready.json" > "$run_dir/metadata.json"
python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); names={"cax","gateway","agency-a","agency-b","agency-c","agency-d"}; print(",".join(str(p["pid"]) for p in d["processes"] if p["name"] in names))' "$run_dir/fixture/ready.json" > "$run_dir/app-pids.txt"
go build -o "$run_dir/performance" ./tests/performance
sh -c 'echo $$ > "$1"; shift; exec "$@"' sh "$run_dir/load.pid" "$run_dir/performance" \
  -base-url http://cax.localhost:41080 \
  -metrics-origin https://cax.localhost:42440 \
  -metrics-keys-dir "$run_dir/fixture/keys" -duration 601s \
  -uncached-duration 60s -sessions 200 -rps 20 -idle 10s \
  -pid-file "$run_dir/app-pids.txt" -output "$run_dir/workload.json" &
load_pid=$!
```

Once `load.pid` exists, start `scripts/sample-performance.py --root
"$run_dir/fixture" --load-pid-file "$run_dir/load.pid" --samples
"$run_dir/processes.jsonl" --overhead "$run_dir/overhead.jsonl"`; it samples
until stopped, and signals no observed process. During the warm phase, run
`scripts/performance-governance.py --root "$run_dir/fixture" --output
"$run_dir/governance.json"` after the warm-phase message appears. Stop the sampler process you started
after `wait "$load_pid"`, then run:

```sh
python3 scripts/validate-performance.py --report "$run_dir/workload.json" --output "$run_dir/assessment.json"
python3 scripts/performance-audit.py --report "$run_dir/workload.json" --database-env "$run_dir/fixture/database.env" --output "$run_dir/decisions.json"
python3 scripts/summarize-performance.py --report "$run_dir/workload.json" --metadata "$run_dir/metadata.json" --samples "$run_dir/processes.jsonl" --overhead "$run_dir/overhead.jsonl" --output "$run_dir/resources.json"
```

 The output directories are private; publish only reviewed aggregate and
sanitized evidence. The sampler and governance driver themselves, other projects
and desktop activity are additional host overhead unless separately measured.
