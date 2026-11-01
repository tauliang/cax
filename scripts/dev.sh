#!/usr/bin/env bash
# Foreground local-only stack. Ctrl-C stops every child and its own database.
set -euo pipefail
umask 077
ulimit -c 0
cd "$(dirname "$0")/.."
export CAX_LOCAL_DIR="${CAX_LOCAL_DIR:-$PWD/var}"
mkdir -p "$CAX_LOCAL_DIR" bin
if ! python3 -c 'import os,sys;sys.exit(0 if os.stat(sys.argv[1]).st_mode & 0o777 == 0o700 else 1)' "$CAX_LOCAL_DIR"; then
  echo 'CAX_LOCAL_DIR must have mode 0700' >&2; exit 1
fi
for service in devsetup fixture-idp gateway cax mock-agency democtl; do
  go build -trimpath -o "bin/$service" "./cmd/$service"
done
npm --prefix web run build
npm --prefix agency-web run build
if [ ! -e "$CAX_LOCAL_DIR/config.jws" ]; then
  bin/devsetup --local-fixture --provider "${CAX_PROVIDER:-idme}" --synthetic-profile "${CAX_SYNTHETIC_PROFILE:-}" --base-port "${CAX_LOCAL_BASE_PORT:-8080}" --keys-dir "$CAX_LOCAL_DIR/keys" --manifest-file "$CAX_LOCAL_DIR/config.jws"
fi
pids=()
db_started=false
cleanup() {
  trap - EXIT INT TERM
  for pid in "${pids[@]:-}"; do [ -z "$pid" ] || kill "$pid" 2>/dev/null || true; done
  for pid in "${pids[@]:-}"; do [ -z "$pid" ] || wait "$pid" 2>/dev/null || true; done
  if $db_started; then pg_ctl -D "$CAX_LOCAL_DIR/postgres" -m fast -w stop >/dev/null; fi
}
trap cleanup EXIT
trap 'exit 0' INT TERM
python3 scripts/dev-db.py
db_started=true
set -a
source "$CAX_LOCAL_DIR/local.env"
source "$CAX_LOCAL_DIR/database.env"
set +a
export CAX_WEB_DIR="$PWD/web/dist"
export CAX_REVIEWER_WEB_DIR="$PWD/agency-web/dist"
common=("PATH=$PATH" "CAX_MODE=$CAX_MODE" "CAX_SYNTHETIC_PROFILE=${CAX_SYNTHETIC_PROFILE:-}" "CAX_KEYS_DIR=$CAX_KEYS_DIR" "CAX_CONFIG_FILE=$CAX_CONFIG_FILE" "CAX_CONFIG_SIGNER=$CAX_CONFIG_SIGNER")
# Log names are fixed; process output never includes request bodies or tokens.
if [ "$CAX_ALLOW_FIXTURE" = true ]; then
  env -i "${common[@]}" "CAX_ALLOW_FIXTURE=$CAX_ALLOW_FIXTURE" "IDME_CLIENT_ID=${IDME_CLIENT_ID:-}" "IDME_CLIENT_SECRET=${IDME_CLIENT_SECRET:-}" "LOGIN_GOV_CLIENT_ID=${LOGIN_GOV_CLIENT_ID:-}" "FIXTURE_CLIENT_PUBLIC_KEY_FILE=${FIXTURE_CLIENT_PUBLIC_KEY_FILE:-}" "FIXTURE_ISSUER=$FIXTURE_ISSUER" "FIXTURE_REDIRECT_URI=$FIXTURE_REDIRECT_URI" "CAX_FULLSTACK_URL=$CAX_FULLSTACK_URL" bin/fixture-idp >"$CAX_LOCAL_DIR/fixture-idp.log" 2>&1 & pids+=("$!")
  for attempt in {1..50}; do
    if curl -fsS "$FIXTURE_ISSUER/healthz" >/dev/null 2>&1; then break; fi
    sleep 0.1
  done
fi
env -i "${common[@]}" "CAX_ALLOW_FIXTURE=$CAX_ALLOW_FIXTURE" "IDME_CLIENT_ID=${IDME_CLIENT_ID:-}" "IDME_CLIENT_SECRET=${IDME_CLIENT_SECRET:-}" "IDME_SCOPE=${IDME_SCOPE:-}" "LOGIN_GOV_PRIVATE_KEY_FILE=${LOGIN_GOV_PRIVATE_KEY_FILE:-}" bin/gateway >"$CAX_LOCAL_DIR/gateway.log" 2>&1 & pids+=("$!"); gateway_pid=$!
agency_pids=()
for suffix in A B C D; do
  dsn_name="CAX_AGENCY_${suffix}_DSN"
  token_name="CAX_OPERATOR_TOKEN_${suffix}"
  if [ -z "${!dsn_name:-}" ]; then continue; fi
  agency_id="agency-$(printf '%s' "$suffix" | tr 'A-Z' 'a-z')"
  env -i "${common[@]}" "CAX_REVIEWER_WEB_DIR=$CAX_REVIEWER_WEB_DIR" "CAX_AGENCY_ID=$agency_id" "$dsn_name=${!dsn_name}" "$token_name=${!token_name}" bin/mock-agency >"$CAX_LOCAL_DIR/$agency_id.log" 2>&1 &
  pids+=("$!"); agency_pids+=("$!")
done
env -i "${common[@]}" "CAX_WEB_DIR=$CAX_WEB_DIR" bin/cax >"$CAX_LOCAL_DIR/cax.log" 2>&1 & pids+=("$!"); portal_pid=$!
(IFS=,; printf '%s\n' "$gateway_pid,$portal_pid,${agency_pids[*]}") >"$CAX_LOCAL_DIR/processes.txt"
printf '%s\n' "Local synthetic CAX: $CAX_FULLSTACK_URL" "Ctrl-C stops services and PostgreSQL. Provider configuration controls local fixture versus real sandbox sign-in."
while :; do
  for pid in "${pids[@]}"; do
    if ! kill -0 "$pid" 2>/dev/null; then echo 'A service stopped; inspect private local logs.' >&2; exit 1; fi
  done
  sleep 1
done
