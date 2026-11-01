# Local failure and recovery proof

E12.3 exercises the existing validators and current agency authorization. The
fault controller lives only in `tests/failure/supervisor.py`; no production
configuration, validator, endpoint, schema, or cryptographic trust was changed.
See the [criterion evidence](evidence/enrichment/E12.3.md) for measured results.

## Reproduce the owned synthetic run

Use PostgreSQL, Go, Node and Chrome installed as described in the development
runbook. Build both frontend assets once. This harness builds binaries inside
its fresh private directory; it reads the existing frontend `dist` directories.
Do not rebuild those assets during a run. Run from the repository root:

```sh
npm --prefix web run build
npm --prefix agency-web run build
run_parent=$(mktemp -d /private/tmp/cax-failure.XXXXXX)
run_root="$run_parent/stack"
python3 tests/failure/supervisor.py --root "$run_root" --base 39080 --pgport 59433
```

In another terminal, set `run_root` to that exact owned path, source only its
private environment, and run the browser test:

```sh
set -a
source "$run_root/local.env"
source "$run_root/database.env"
set +a
unset NO_COLOR
FORCE_COLOR=0 CAX_FAILURE_ROOT="$run_root" CAX_TEST_PROVIDER=synthetic \
  PLAYWRIGHT_CHANNEL=chrome npx --prefix web playwright test \
  --config web/playwright.failure.config.ts --grep 'lost event'
```

No secrets should be printed or copied into evidence. The root is created with
mode 0700 and existing state is refused. Signed metadata and independent agency
credentials are newly provisioned. The supervisor owns the exact child handles,
records PID/start identity, and checks identity before signalling. Targeted
stop/start keeps the other children and PostgreSQL running. Shutdown uses
bounded TERM, then KILL if necessary, joins each owned child, and fast-stops
only its own database. Ctrl-C the supervisor; verify `stopped.json`, database
status and owned ports before removing this run's keys/database. Never signal
processes found by a broad search, reuse an unknown private state directory,
stop root-managed Compose, or operate on the registered actual Login.gov state.

The private0700 Unix socket accepts only fixed actions for these owned service
names. There is no arbitrary command, PID, URL, real-provider or staging option.
Each service receives its own role's environment, not another agency's database
or operator credentials. Tests cover sibling survival, bounded stubborn-child
cleanup, changed-start identity refusal, existing-state refusal, role isolation
and the two allowlisted local fixture profiles.

## Startup failure and retryable cleanup

Setup operations run in separately owned process groups with a 60-second
per-command deadline. SIGTERM and SIGINT handlers are installed before stack
construction. During startup, signals request cancellation; the current helper
settles, and cancellation is checked after each setup operation and readiness
phase before another service can launch. Timeout, nonzero exit and exceptional
helper completion settle its owned descendants before any PostgreSQL probe.
The constructor cleans its own partial state before returning or raising.

POSIX `waitid(WNOWAIT)` observes setup completion without reaping the group leader.
Its original PID remains reserved through the last permitted group signal; only
then is it reaped. After reaping, cleanup performs read-only numeric PGID/state
observations and never signals that numeric group again. Unsupported hosts fail
before allocating a helper. On macOS, zombie-only groups can reject `killpg` with
EPERM: a complete read-only observation while the leader is reserved may prove
there are no live members, allowing reaping without a signal. Inspection errors,
unknown states or EPERM with a live member stay unresolved. No unrelated process
commands or secret-bearing arguments are collected by this group observation.

Database acquisition is recorded before invoking the helper because provisioning
can fail after PostgreSQL starts. Cleanup validates the fresh root's inode/owner/
mode, PGDATA path, postmaster PID, process command and start identity. Unknown or
changed identities and status errors remain unresolved; they are not signalled
or recorded as stopped. An unresolved setup helper also prevents a premature
claim that database cleanup is complete.

Child cleanup attempts every independent child even when one fails, then attempts
independent database cleanup. `stopped.json` records `cleanup_complete` and named
`unresolved` failures. `closed` becomes true only after all resources resolve;
calling `close()` again retries unresolved work. Never remove a root with
unresolved resources. Lifecycle regression fixtures use the same retention rule.

Configured waits are finite: setup commands 60 seconds, process identity probes
2 seconds, database command inspection 3 seconds, PostgreSQL status 3 seconds,
PostgreSQL stop 12 seconds (its own stop deadline is 10), and child TERM/KILL/group
settlement waits 5 seconds each. A conservative bound for cancellation plus the
bounded cleanup calls is 200 seconds across this fixed seven-service stack and
its optional delivery-lock child; this excludes operating-system scheduling and
regular filesystem I/O, and is not an immediate startup-cancellation promise.
The gated startup SIGTERM/SIGINT and setup-descendant timeout tests exercise
actual owned processes and PostgreSQL, with complete cleanup verified afterward.

## Faults and authority

`hold-delivery` stops only agency A, acquires the existing delivery leadership
advisory lock in an owned database child, then restarts A against its retained
database. Its citizen/reviewer APIs remain available; the real delivery worker
waits for leadership. This is a synthetic delivery-component stall, not a change
to the worker or its validation. `release-delivery` releases that child; normal
workers sign, use pinned mTLS, and receive the real receiver's acknowledgments.

`drop-one-event` requires this owned local fixture and an active owned delivery
hold. One exact latest grant event ID is selected and deleted transactionally.
This is an explicitly counted **DROP fault**, never an acknowledgment or drain.
No truncate/reset, global cleanup or manual recovery ACK occurs. Surviving
pending work is left intact and must drain through the real delivery channel.
The grant and audit transaction remains committed.

For **each** suspended, revoked and expired grant, one browser scenario observes
queued change, an explicit one-event drop, the previously active cached display,
next-launch403 and an already-open resource403. Suspended/revoked cases also
verify that the ordinary server-cache status remains active before the denied
launch. Expiry uses wall-clock time: server-cache validity correctly ends at the
grant deadline; only the browser's already-rendered active confirmation remains.
The first expired resource read materializes expiration and its event, which is
then dropped before both protected access checks are repeated. No fixture clock
changes JWT, session, assertion, metadata or TLS time.

Stopping A preserves B's current response and CAX/gateway/B/C/D process identities.
A returns `unavailable`/`indeterminate`, not an eligibility denial. Gateway stop
causes an already-open resource503 at its required introspection; after gateway
restart the lost transient context causes403. CAX restart also loses its transient
session. Agency restart retains grants, audits and queue rows, but does not promise
to preserve browser/reviewer sessions.

The existing revocation bound is **the next protected request**, with no status
cache used as authorization. Every open-resource read introspects the gateway
and evaluates the current agency grant. Unreachable introspection fails closed
as unavailable. Events only accelerate display invalidation; status cache is
bounded by its supporting validity and at most 120 seconds. Assertion<=60seconds,
launch<=30seconds/single use, citizen idle 15 minutes and absolute 60 minutes remain
unchanged. This is neither provider-wide logout nor an upstream Login.gov feed.

Deterministic Go cases additionally cover duplicate/reordered delivery, invalid
signature/algorithm/audience/service/caller, expired subscriptions, concurrent
10,000-record capacity admission with whole-transaction rollback, retained lease
recovery, stale generations after withdrawal/logout/restart, atomic deduplication,
and passive event application that cannot extend citizen idle lifetime. These
use the real pinned validators and local mTLS, not permissive response mocks.

## Measurements and privacy boundaries

The fixed native workload schedules 20 cycles, each with one suspend and one
resume, concurrency 1 and a target 250ms cycle interval. Delivery stays held for
at least 5 seconds. There are 20 explicitly uncached dashboard calls. Explicit
start/release/drained timestamps, scheduled/completed/failure counts, agency-local
aggregate decision/audit counts, queue samples and delivery counters are retained.
Counters are baselined after the workload's agency restart. Process cumulative
CPU and RSS are sampled before, during and after the phase by owned PID/start
identity. Application scope is CAX+gateway+four agencies; the fixture and owned
SQL lock child are separate overhead. PostgreSQL, Chrome and test-driver resource
usage are excluded, not treated as zero. Maximum RSS means maximum **observed
sample**, not continuous peak, and shared pages may be counted more than once.

Lag is the oldest queued event's wall-clock age at release plus the observed
time to queue-empty. Polling resolution and sequential aggregate queries are
part of that observation; it is not exact per-event ACK latency. Delivery
`latency_seconds_total` measures HTTP attempt duration separately. Failed runs
are retained and described; a failed test is never reported as a successful
measurement. T15's four-agency/five-bundle / 200-session ten-minute release workload
and the existing footprint budgets remain separate requirements, with no waiver.

Canaries for subject/token/profile/evidence/stable join key enter the real CAX
HTTP parser and must receive400 without echo. The scan also includes the actual
fixture upstream subject and agency-private subject/account aliases. It checks
CAX API response bodies, browser cookie/local/session storage, all seven owned
application logs and the aggregate test artifact; only hit counts/labels are
retained. The intentionally injected request body and agency-private database
are source locations, not leakage findings. Traces/screenshots/video are off.
No deployed reverse proxy, external common telemetry collector or production
ingress exists in this local run; their inspection remains pending when provided.

## Provider separation and human gate

A separate fresh stack can use `--profile logingov-fixture` with a different base
and PostgreSQL port. Its browser command adds
`CAX_FAILURE_PROFILE=logingov-fixture` and uses `--grep 'Login.gov-profile'`.
That test signs in using the local Person A fixture, exercises only synthetic
agency outage/recovery, and records `human_mfa:false` and
`actual_provider_traffic:false`. It is not a real Login.gov sign-in.

Actual Login.gov smoke remains opt-in and human assisted. The registered app's
scope/ACR/callback, gateway-only key, provider endpoints and TLS/signature rules
must remain unchanged. Once the owner supplies an available authorized runtime,
a human signs in and performs MFA, opens the synthetic agency resource, then the
owner controls only that runtime's agency/delivery channel to repeat outage,
recovery and revocation. Record sanitized results separately from fixture load.
The current actual 18080 runtime is offline for an unknown reason and was not
restarted, migrated, reset or inspected by this task. This fixture-only
supervisor cannot attach to it. Real logout with late delivery followed by an
authorized second account is a separate pending human gate; only one actual
account is currently authorized. No second account or MFA evidence is invented.
