#!/usr/bin/env python3
"""Count agency decisions in benchmark windows without exporting identity rows."""
import argparse
from datetime import datetime
import json
import os
from pathlib import Path
import shlex
import subprocess
from urllib.parse import urlparse, parse_qs, unquote

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--report', required=True)
    parser.add_argument('--database-env', required=True)
    parser.add_argument('--output', required=True)
    args = parser.parse_args()
    secret = Path(args.database_env)
    if secret.is_symlink() or secret.stat().st_mode & 0o077:
        raise SystemExit('Database environment must be a private regular file')
    values = {}
    for line in secret.read_text().splitlines():
        words = shlex.split(line.removeprefix('export '))
        if len(words) == 1 and '=' in words[0]:
            key, value = words[0].split('=', 1)
            values[key] = value
    report = json.loads(Path(args.report).read_text())
    result = {'method': 'agency-local persisted status decision counts; cache/coalescing not inferred', 'phases': []}
    for phase in report['phases']:
        start = phase['started_at']
        end = phase['ended_at']
        for value in (start, end):
            datetime.fromisoformat(value.replace('Z', '+00:00'))
        counts = {}
        for suffix in ('A', 'B', 'C', 'D'):
            url = urlparse(values['CAX_AGENCY_' + suffix + '_DSN'])
            if url.scheme not in ('postgres', 'postgresql') or url.hostname != '127.0.0.1':
                raise SystemExit('Only local synthetic databases are allowed')
            env = {'PATH': os.environ['PATH'], 'PGHOST': url.hostname, 'PGPORT': str(url.port),
                   'PGDATABASE': unquote(url.path[1:]), 'PGUSER': unquote(url.username),
                   'PGPASSWORD': unquote(url.password), 'PGSSLMODE': parse_qs(url.query).get('sslmode', ['verify-full'])[0]}
            sql = f"SELECT count(*) FROM decisions WHERE action='status' AND checked_at >= '{start}'::timestamptz AND checked_at < '{end}'::timestamptz;"
            process = subprocess.run(['psql', '-X', '-A', '-t', '-v', 'ON_ERROR_STOP=1'], input=sql, env=env, text=True, capture_output=True)
            if process.returncode:
                raise SystemExit('Agency aggregate query failed; no database diagnostics exported')
            counts['agency-' + suffix.lower()] = int(process.stdout.strip())
        total = sum(counts.values())
        result['phases'].append({'name': phase['name'], 'agency_status_decisions': counts, 'total_persisted_status_decisions': total, 'persisted_decisions_per_second': {k: v / phase['elapsed_seconds'] for k, v in counts.items()} })
    with open(args.output, 'x') as output:
        json.dump(result, output, indent=2)
    print('Saved aggregate-only agency call/cache accounting.')

if __name__ == '__main__':
    main()
