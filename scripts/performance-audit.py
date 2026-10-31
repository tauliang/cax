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
    resources = {item['label']: item['at'] for item in report['resources']}
    result = {'method': 'agency-local persisted status decision counts; cache hits inferred from two selected services per successful dashboard', 'phases': []}
    start = resources['setup_end']
    for phase in report['phases']:
        end = resources[phase['name'] + '_end']
        for value in (start, end):
            datetime.fromisoformat(value.replace('Z', '+00:00'))
        counts = {}
        for suffix in ('A', 'B'):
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
        opportunities = phase['successes'] * 2
        result['phases'].append({'name': phase['name'], 'agency_status_decisions': counts, 'total_agency_status_calls': total,
                                 'cache_or_coalescing_hits_inferred': opportunities - total, 'selected_service_opportunities': opportunities})
        start = end
    with open(args.output, 'x') as output:
        json.dump(result, output, indent=2)
    print('Saved aggregate-only agency call/cache accounting.')

if __name__ == '__main__':
    main()
