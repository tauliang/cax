#!/usr/bin/env bash
# Explicit local fixture containers. This script addresses only its own project.
set -euo pipefail
umask 077
repo=$(cd "$(dirname "$0")/.." && pwd)
cd "$repo"
action=${1:-up}
if [ "$#" -gt 0 ]; then shift; fi
case "$action" in setup|build|up|down|destroy|reset|status|inspect|plan|smoke|operator|config|legacy-up|legacy-inspect|legacy-stop|legacy-start-verified|legacy-model-verified) ;; *) echo 'Use setup, build, up, down, destroy, status, smoke, operator, or config.' >&2; exit 2 ;; esac
if [ "${1:-}" = --fixture-artifacts ]; then
  export CAX_COMPOSE_FIXTURE_ARTIFACTS=true; shift
fi
if [ "$action" = destroy ] || [ "$action" = reset ]; then
  if [ "$#" -ne 2 ] || [ "$1" != --confirm ]; then echo 'Explicit --confirm PROJECT is required; this removes all owned synthetic state.' >&2; exit 2; fi
  export CAX_CONFIRM_PROJECT="$2"; shift 2
fi
if [ "$action" != operator ] && [ "$#" -ne 0 ]; then echo 'Unexpected arguments.' >&2; exit 2; fi
export CAX_COMPOSE_BASE_PORT=${CAX_COMPOSE_BASE_PORT:-18080}
export CAX_COMPOSE_PROJECT=${CAX_COMPOSE_PROJECT:-cax-local}
export CAX_COMPOSE_DIR=${CAX_COMPOSE_DIR:-$repo/var-compose}
CAX_COMPOSE_DIR=$(python3 - "$repo" "$CAX_COMPOSE_DIR" "$CAX_COMPOSE_BASE_PORT" "$CAX_COMPOSE_PROJECT" <<'PY'
from pathlib import Path
import re, sys
repo, raw, base, project = sys.argv[1:]
path = Path(raw)
if path.is_symlink(): raise SystemExit('Local state cannot be a symlink')
path = path.resolve()
if path.parent != Path(repo) or not path.name.startswith('var-'):
    raise SystemExit('CAX_COMPOSE_DIR must be an ignored repository var-* directory')
if not base.isdecimal() or not 1024 <= int(base) <= 65535-1365:
    raise SystemExit('CAX_COMPOSE_BASE_PORT must be 1024..64170')
if not re.fullmatch(r'[a-z0-9][a-z0-9_-]{1,62}', project):
    raise SystemExit('Invalid dedicated Compose project name')
print(path)
PY
)
export CAX_COMPOSE_DIR
export CAX_COMPOSE_UID=$(id -u) CAX_COMPOSE_GID=$(id -g)
export CAX_PORTAL_PORT=$CAX_COMPOSE_BASE_PORT
export CAX_GATEWAY_PORT=$((CAX_COMPOSE_BASE_PORT+1))
export CAX_AGENCY_A_PORT=$((CAX_COMPOSE_BASE_PORT+2))
export CAX_AGENCY_B_PORT=$((CAX_COMPOSE_BASE_PORT+3))
export CAX_AGENCY_C_PORT=$((CAX_COMPOSE_BASE_PORT+4))
export CAX_AGENCY_D_PORT=$((CAX_COMPOSE_BASE_PORT+5))
export CAX_REVIEWER_A_PORT=$((CAX_COMPOSE_BASE_PORT+20))
export CAX_REVIEWER_B_PORT=$((CAX_COMPOSE_BASE_PORT+21))
export CAX_REVIEWER_C_PORT=$((CAX_COMPOSE_BASE_PORT+22))
export CAX_REVIEWER_D_PORT=$((CAX_COMPOSE_BASE_PORT+23))
export CAX_FIXTURE_PORT=$((CAX_COMPOSE_BASE_PORT+9))
compose() {
  local profiles=() overrides=()
  if [ "${CAX_COMPOSE_FIXTURE_ARTIFACTS:-}" = true ]; then overrides+=(--file "$repo/deploy/compose.artifacts.yaml"); fi
  if [[ "$action" = legacy-* ]]; then overrides+=(--file "$repo/deploy/compose.legacy.yaml"); fi
  if [ -f "$CAX_COMPOSE_DIR/env/agency-c.env" ]; then profiles=(--profile college); overrides+=(--file "$repo/deploy/compose.college.yaml"); fi
  # Only commands which resolve or create published ports need current signed
  # metadata. Cleanup and inspection must still work after metadata expires.
  if [ "$action" = config ] || [ "$action" = build ] || [ "$action" = up ] || [ "$action" = legacy-start-verified ] || [ "$action" = legacy-model-verified ]; then
    local reviewer
    if [[ "$action" = legacy-* ]]; then
      reviewer=$(python3 scripts/compose-legacy.py reviewer) || return 1
    else
      reviewer=$("$CAX_COMPOSE_DIR/bin/devsetup" --inspect-reviewer --keys-dir "$CAX_COMPOSE_DIR/keys" --manifest-file "$CAX_COMPOSE_DIR/config/config.jws") || return 1
    fi
    if [ "$reviewer" = enabled ]; then overrides+=(--file "$repo/deploy/compose.reviewer.yaml"); elif [ "$reviewer" != disabled ]; then echo 'Invalid signed reviewer capability.' >&2; return 1; fi
  fi
  docker compose ${profiles[@]+"${profiles[@]}"} --parallel 1 --env-file /dev/null --project-directory "$repo" --project-name "$CAX_COMPOSE_PROJECT" --file "$repo/deploy/compose.local.yaml" ${overrides[@]+"${overrides[@]}"} "$@"; }
check_state() {
  python3 - "$CAX_COMPOSE_DIR" "$CAX_COMPOSE_BASE_PORT" "$CAX_COMPOSE_PROJECT" <<'PY'
from pathlib import Path
import json, stat, sys
root, base, project = Path(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
if root.is_symlink() or not root.is_dir() or root.stat().st_mode & 0o077:
    raise SystemExit('Local state must be a private real directory')
marker = root/'.compose-ready'
if marker.is_symlink() or not marker.is_file(): raise SystemExit('Incomplete or unowned local Compose state; use a fresh var-* directory')
metadata = json.loads(marker.read_text())
if metadata != {'base':base, 'project':project, 'path':str(root)}:
    raise SystemExit('State belongs to a different port range or Compose project')
if any(path.is_symlink() for path in root.rglob('*')): raise SystemExit('Local Compose state contains a symlink')
for path in [*root.glob('env/*.env'), root/'db-init/admin-password', root/'db-init/init.sql']:
    if path.is_symlink() or not path.is_file() or path.stat().st_mode & 0o077:
        raise SystemExit('Unsafe local Compose secret file')
PY
}
check_project() {
  python3 scripts/compose-ownership.py check >/dev/null
}
write_operator_wrapper() {
  python3 - "$CAX_COMPOSE_DIR" "$CAX_COMPOSE_BASE_PORT" "$CAX_COMPOSE_PROJECT" "$repo" <<'PY_WRAPPER'
from pathlib import Path
import os, shlex, sys
root, base, project, repo = sys.argv[1:]
path = Path(root)/'democtl'
if path.exists() or path.is_symlink():
    if path.is_symlink() or not path.is_file() or path.stat().st_mode & 0o077:
        raise SystemExit('Unsafe operator wrapper')
else:
    text = '#!/usr/bin/env bash\nset -euo pipefail\n'
    for key,value in [('CAX_COMPOSE_DIR',root),('CAX_COMPOSE_BASE_PORT',base),('CAX_COMPOSE_PROJECT',project)]:
        text += f'export {key}={shlex.quote(value)}\n'
    text += 'exec '+shlex.quote(str(Path(repo)/'scripts/compose-local.sh'))+' operator "$@"\n'
    fd = os.open(path,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o700)
    with os.fdopen(fd,'w') as output: output.write(text)
PY_WRAPPER
}
prepare() {
  if [ -f "$CAX_COMPOSE_DIR/.compose-ready" ]; then
    check_state
    if [ ! -f "$CAX_COMPOSE_DIR/local-project.jws" ]; then echo 'Unsigned legacy state is preserved; use legacy-inspect or explicit legacy-up. Reset/destroy are unavailable.' >&2; return 1; fi
    if [ "$action" = up ] || [ "$action" = build ]; then python3 scripts/compose-ownership.py stopped >/dev/null; fi
    write_operator_wrapper
    export CAX_COMPOSE_RUN_ID=$(python3 scripts/compose-ownership.py run-id)
    return
  fi
  if [ -d "$CAX_COMPOSE_DIR" ] && [ -n "$(find "$CAX_COMPOSE_DIR" -mindepth 1 -maxdepth 1 ! -name .compose.lock -print -quit)" ]; then
    echo 'Partial or unowned state directory; choose a fresh CAX_COMPOSE_DIR.' >&2; exit 1
  fi
  mkdir -p "$CAX_COMPOSE_DIR/bin"
  chmod 700 "$CAX_COMPOSE_DIR"
  env -i "PATH=$PATH" "HOME=$HOME" "GOCACHE=/tmp/cax-go-cache" go build -trimpath -o "$CAX_COMPOSE_DIR/bin/devsetup" ./cmd/devsetup
  env -i "PATH=$PATH" "$CAX_COMPOSE_DIR/bin/devsetup" --lifecycle-events --local-fixture --provider "${CAX_PROVIDER:-idme}" --synthetic-profile "${CAX_SYNTHETIC_PROFILE:-}" --base-port "$CAX_COMPOSE_BASE_PORT" --keys-dir "$CAX_COMPOSE_DIR/keys" --manifest-file "$CAX_COMPOSE_DIR/config.jws"
  python3 - "$CAX_COMPOSE_DIR" "$CAX_COMPOSE_BASE_PORT" "$CAX_COMPOSE_PROJECT" <<'PY'
from pathlib import Path
import json, os, secrets, shlex, shutil, sys
root, base, project = Path(sys.argv[1]), int(sys.argv[2]), sys.argv[3]
def private(path, data):
    fd = os.open(path, os.O_WRONLY|os.O_CREAT|os.O_EXCL, 0o600)
    with os.fdopen(fd, 'w') as output: output.write(data)
def directory(path): path.mkdir(mode=0o700)
values = {}
for line in (root/'local.env').read_text().splitlines():
    words = shlex.split(line)
    if len(words) != 1 or '=' not in words[0]: raise SystemExit('Invalid generated local environment')
    key, value = words[0].split('=',1)
    values[key] = value
directory(root/'layouts'); directory(root/'env'); directory(root/'db-init'); directory(root/'config')
shutil.copy2(root/'config.jws', root/'config/config.jws')
for role in ('cax','gateway','agency-a','agency-b','agency-c','agency-d','operator'):
    layout = root/'layouts'/role
    directory(layout)
    shutil.copytree(root/'keys'/role, layout/role)
    shutil.copytree(root/'keys/public', layout/'public')
    if role == 'operator':
        directory(layout/'gateway')
        for agency in ('agency-a','agency-b','agency-c','agency-d'):
            shutil.copy2(root/'keys/gateway'/f'{agency}.derivation',layout/'gateway'/f'{agency}.derivation')
def env(role, entries):
    if role in ('gateway','fixture') and 'CAX_SYNTHETIC_PROFILE' in values: entries += [('CAX_SYNTHETIC_PROFILE',values['CAX_SYNTHETIC_PROFILE'])]
    if role == 'fixture' and 'CAX_SYNTHETIC_PROFILE' in values: entries += [('CAX_ALLOW_FIXTURE','true')]
    private(root/'env'/f'{role}.env', ''.join(f'{key}={value}\n' for key,value in entries))
if 'LOGIN_GOV_PRIVATE_KEY_FILE' in values:
    env('gateway',[('CAX_ALLOW_FIXTURE','true'),('LOGIN_GOV_PRIVATE_KEY_FILE','/run/cax/gateway/login-gov-client.pem')])
    env('fixture',[(key,values[key]) for key in ('LOGIN_GOV_CLIENT_ID','FIXTURE_ISSUER','FIXTURE_REDIRECT_URI','CAX_FULLSTACK_URL')]+[('FIXTURE_CLIENT_PUBLIC_KEY_FILE','/run/fixture-public/login-gov-client.pub.pem')])
else:
    env('gateway', [(key,values[key]) for key in ('CAX_ALLOW_FIXTURE','IDME_CLIENT_ID','IDME_CLIENT_SECRET','IDME_SCOPE')])
    env('fixture', [(key,values[key]) for key in ('IDME_CLIENT_ID','IDME_CLIENT_SECRET','FIXTURE_ISSUER','FIXTURE_REDIRECT_URI','CAX_FULLSTACK_URL')])
env('operator', [(key,values[key]) for key in ('CAX_OPERATOR_TOKEN_A','CAX_OPERATOR_TOKEN_B','CAX_OPERATOR_TOKEN_C','CAX_OPERATOR_TOKEN_D')])
private(root/'db-init/admin-password',secrets.token_hex(32)+'\n')
sql = []
for suffix in ('a','b','c','d'):
    password = secrets.token_hex(32)
    role = f'cax_agency_{suffix}'
    sql += [f"CREATE ROLE {role} LOGIN PASSWORD '{password}';",f'CREATE DATABASE {role} OWNER {role};',f'REVOKE CONNECT ON DATABASE {role} FROM PUBLIC;']
    env(f'agency-{suffix}',[(f'CAX_AGENCY_{suffix.upper()}_DSN',f'postgres://{role}:{password}@127.0.0.1:5432/{role}?sslmode=disable'),(f'CAX_OPERATOR_TOKEN_{suffix.upper()}',values[f'CAX_OPERATOR_TOKEN_{suffix.upper()}'])])
private(root/'db-init/init.sql','\n'.join(sql)+'\n')
private(root/'.compose-ready',json.dumps({'base':base,'project':project,'path':str(root)})+'\n')
PY
  check_state
  export CAX_COMPOSE_RUN_ID=$(python3 scripts/compose-ownership.py init)
  write_operator_wrapper
}
wait_http() {
  local host=$1 port=$2 path=$3
  for attempt in {1..120}; do
    if curl --noproxy '*' --resolve "$host:$port:127.0.0.1" --connect-timeout 1 --max-time 2 -fsS "http://$host:$port$path" >/dev/null 2>&1; then return 0; fi
    sleep 1
  done
  echo "Local endpoint failed readiness: $host:$port$path" >&2
  return 1
}
fixture_health() {
  if grep -qx 'CAX_SYNTHETIC_PROFILE=synthetic-validated-v1' "$CAX_COMPOSE_DIR/env/fixture.env"; then
    wait_http 127.0.0.1 "$CAX_FIXTURE_PORT" /synthetic/healthz
  else
    wait_http 127.0.0.1 "$CAX_FIXTURE_PORT" /healthz
  fi
}
smoke() {
  wait_http cax.localhost "$CAX_PORTAL_PORT" /healthz
  wait_http gateway.localhost "$CAX_GATEWAY_PORT" /readyz
  wait_http agency-a.localhost "$CAX_AGENCY_A_PORT" /readyz
  wait_http agency-b.localhost "$CAX_AGENCY_B_PORT" /readyz
  if [ -f "$CAX_COMPOSE_DIR/env/agency-c.env" ]; then
    wait_http agency-c.localhost "$CAX_AGENCY_C_PORT" /readyz
    wait_http agency-d.localhost "$CAX_AGENCY_D_PORT" /readyz
  fi
  fixture_health
  curl --noproxy '*' --resolve "cax.localhost:$CAX_PORTAL_PORT:127.0.0.1" -fsS "http://cax.localhost:$CAX_PORTAL_PORT/api/catalog" >/dev/null
  # Exercise real table permissions in both directions after agency migrations.
  local pairs=('a b' 'b a')
  if [ -f "$CAX_COMPOSE_DIR/env/agency-c.env" ]; then pairs+=('c d' 'd c' 'a c' 'c a' 'b d' 'd b'); fi
  for pair in "${pairs[@]}"; do
    read -r caller target <<<"$pair"
    if compose exec -T postgres psql -X -v ON_ERROR_STOP=1 -U cax_local_admin -d "cax_agency_$target" -c "SET ROLE cax_agency_$caller; SELECT count(*) FROM accounts;" >/dev/null 2>&1; then
      echo 'Agency database isolation check failed.' >&2; return 1
    fi
  done
  echo 'Local Compose readiness, public catalog, and agency database isolation passed.'
}
case "$action" in
  legacy-up|legacy-inspect|legacy-stop) check_state; python3 scripts/compose-legacy.py "$action" ;;
  legacy-start-verified)
    python3 scripts/compose-legacy.py verify >/dev/null
    check_state
    if [ "${CAX_COMPOSE_FIXTURE_ARTIFACTS:-}" = true ]; then python3 scripts/compose-artifacts.py --legacy-fixture; fi
    compose config --quiet
    compose --profile tools build cax fixture gateway agency-a operator
    python3 scripts/compose-legacy.py prepare-recreation
    compose up -d cax postgres fixture
    fixture_health
    if [ -f "$CAX_COMPOSE_DIR/env/agency-c.env" ]; then compose up -d gateway agency-a agency-b agency-c agency-d; else compose up -d gateway agency-a agency-b; fi
    smoke ;;
  legacy-model-verified) check_state; compose config --format json | python3 scripts/compose-model.py ;;
  setup) prepare; echo 'Private local Compose state is ready.' ;;
  build) prepare; check_project; if [ "${CAX_COMPOSE_FIXTURE_ARTIFACTS:-}" = true ]; then python3 scripts/compose-artifacts.py; fi; compose config --quiet; compose --profile tools build cax fixture gateway agency-a operator; python3 scripts/compose-ownership.py seal >/dev/null ;;
  up)
    prepare; check_project; if [ "${CAX_COMPOSE_FIXTURE_ARTIFACTS:-}" = true ]; then python3 scripts/compose-artifacts.py; fi; compose config --quiet
    trap 'python3 scripts/compose-ownership.py seal >/dev/null || true' EXIT
    compose --profile tools build cax fixture gateway agency-a operator
    compose up -d cax postgres fixture
    fixture_health
    if [ -f "$CAX_COMPOSE_DIR/env/agency-c.env" ]; then
      compose up -d gateway agency-a agency-b agency-c agency-d
    else
      compose up -d gateway agency-a agency-b
    fi
    python3 scripts/compose-ownership.py seal >/dev/null
    smoke
    printf '%s\n' "Local synthetic CAX: http://cax.localhost:$CAX_PORTAL_PORT" ;;
  down) check_state; export CAX_COMPOSE_RUN_ID=$(python3 scripts/compose-ownership.py run-id); check_project; compose stop ;;
  destroy|reset) check_state; python3 scripts/compose-ownership.py destroy ;;
  status|inspect|plan) check_state; python3 scripts/compose-ownership.py inspect ;;
  config) check_state; export CAX_COMPOSE_RUN_ID=$(python3 scripts/compose-ownership.py run-id); compose config --format json | python3 scripts/compose-model.py ;;
  smoke) check_state; export CAX_COMPOSE_RUN_ID=$(python3 scripts/compose-ownership.py run-id); check_project; smoke ;;
  operator) check_state; export CAX_COMPOSE_RUN_ID=$(python3 scripts/compose-ownership.py run-id); check_project; compose run --rm --no-deps operator "$@" ;;
esac
