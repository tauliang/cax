#!/usr/bin/env bash
# Foreground local stack with private build outputs and owned-child cleanup.
set -euo pipefail
umask 077
ulimit -c 0
cd "$(dirname "$0")/.."
exec python3 scripts/native-local.py
