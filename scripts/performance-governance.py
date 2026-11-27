#!/usr/bin/env python3
"""Exercise only a signed, owned local fixture during a performance run.

The output contains aggregate outcomes, not operator responses or credentials.
"""
import argparse
import base64
import json
import os
from pathlib import Path
import subprocess
import time
from datetime import datetime, timezone
from urllib.parse import urlparse
import uuid


def verify_fixture(root):
    if not root.is_absolute() or root.resolve() != root or root.is_symlink() or root.stat().st_uid != os.getuid() or root.stat().st_mode & 0o077:
        raise ValueError('expected an owned private canonical fixture root')
    manifest = root / 'config.jws'
    binary = root / 'bin' / 'devsetup'
    if any(p.is_symlink() or not p.is_file() for p in (manifest, binary, root / 'ready.json', root / 'democtl')):
        raise ValueError('fixture files unavailable')
    result = subprocess.run([str(binary), '--inspect-reviewer', '--keys-dir', str(root / 'keys'), '--manifest-file', str(manifest)], capture_output=True, text=True)
    if result.returncode != 0: raise ValueError('signed fixture validation failed')
    parts = manifest.read_text().split('.')
    payload = json.loads(base64.urlsafe_b64decode(parts[1] + '=' * (-len(parts[1]) % 4)))
    issuer = (payload.get('upstream') or {}).get('issuer') if payload.get('csp_id') == 'logingov' else payload.get('idme_issuer')
    host = urlparse(issuer or '').hostname or ''
    if payload.get('mode') != 'local' or not (host == '127.0.0.1' or host == 'localhost' or host.endswith('.localhost')):
        raise ValueError('only a signed local synthetic provider profile is allowed')


def delivery_counts(root):
    base = int(json.loads((root / 'ready.json').read_text())['base'])
    counts = {}
    for index, suffix in enumerate('abcd'):
        host = f'agency-{suffix}.localhost'
        port = base + 1362 + index
        result = subprocess.run(['curl', '--silent', '--show-error', '--fail', '--noproxy', '*', '--resolve', f'{host}:{port}:127.0.0.1', '--cacert', str(root/'keys/public/ca.crt'), '--cert', str(root/'keys/cax/tls.crt'), '--key', str(root/'keys/cax/tls.key'), f'https://{host}:{port}/internal/v1/delivery-metrics'], capture_output=True, text=True, timeout=5)
        if result.returncode: raise ValueError('fixture delivery metrics unavailable')
        data = json.loads(result.stdout)
        counts[suffix] = {key: value for key, value in data.items() if isinstance(value, (int, float)) and not isinstance(value, bool)}
    return counts


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser()
    parser.add_argument('--root', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--cycles', type=int, default=2)
    parser.add_argument('--interval', type=float, default=10)
    args = parser.parse_args()
    if not 1 <= args.cycles <= 20 or not 0 <= args.interval <= 60: raise SystemExit('invalid workload bounds')
    verify_fixture(args.root)
    result = {'scope':'local synthetic fixture; one synthetic identity', 'started_at':datetime.now(timezone.utc).isoformat(), 'completed':0, 'failed':0, 'by_agency':{x:0 for x in 'abcd'}, 'delivery_before':delivery_counts(args.root)}
    for _ in range(args.cycles):
        for suffix in 'abcd':
            for action in ('suspend','resume'):
                command = [str(args.root / 'democtl'), '--agency', 'agency-'+suffix]
                inspected = subprocess.run(command + ['inspect','--person','person-a'], capture_output=True, text=True)
                try: version = int(json.loads(inspected.stdout)['grant']['version']) if inspected.returncode == 0 else 0
                except (KeyError, TypeError, ValueError): version = 0
                if version:
                    decision = subprocess.run(command + ['grant','--person','person-a','--decision',action,'--expected-version',str(version),'--idempotency-key',str(uuid.uuid4())], capture_output=True, text=True)
                    success = decision.returncode == 0
                else: success = False
                if success: result['completed'] += 1; result['by_agency'][suffix] += 1
                else: result['failed'] += 1
                if args.interval: time.sleep(args.interval)
    result['delivery_after'] = delivery_counts(args.root)
    result['ended_at'] = datetime.now(timezone.utc).isoformat()
    with args.output.open('x') as out: json.dump(result, out, indent=2)
    if result['failed']: raise SystemExit('one or more fixture governance operations failed; aggregate report retained')
    print('Local fixture governance operations completed; aggregate report saved.')

if __name__ == '__main__': main()
