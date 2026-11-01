#!/usr/bin/env python3
"""Opt-in lifecycle check for an explicitly owned, stopped, populated v3 fixture.

Set CAX_COMPOSE_DIR, CAX_COMPOSE_BASE_PORT and CAX_COMPOSE_PROJECT to a
previously provisioned local synthetic project. This starts and stops that
project, rebuilds its images, and never removes volumes or state. Do not use a
real provider or a deployment containing real records.
"""
import base64
import hashlib
import json
import ipaddress
import os
from pathlib import Path
import subprocess
import sys
import time
from urllib.parse import urlparse

ROOT = Path(__file__).resolve().parent.parent
TABLES = ('agency_metadata', 'accounts', 'subject_aliases', 'grants', 'requests',
          'idempotency', 'audit', 'decisions', 'reviewer_identities',
          'reviewer_security_audit', 'agency_schema_version')


def run(args, *, env, check=True):
    result = subprocess.run(args, cwd=ROOT, env=env, stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, text=True)
    if check and result.returncode:
        # Docker and psql error text can contain secrets; do not reproduce it.
        raise RuntimeError('Command failed: ' + args[0] + ' (details suppressed)')
    return result


def main():
    env = os.environ.copy()
    raw = env.get('CAX_COMPOSE_DIR', '')
    base = env.get('CAX_COMPOSE_BASE_PORT', '')
    project = env.get('CAX_COMPOSE_PROJECT', '')
    path = Path(raw)
    if not raw or path.is_symlink() or not path.is_dir():
        raise RuntimeError('Explicit existing owned state directory required')
    path = path.resolve()
    if path.parent != ROOT or not path.name.startswith('var-') or path.stat().st_mode & 0o077:
        raise RuntimeError('State must be a private repository var-* directory')
    if not base.isdecimal() or not 1024 <= int(base) <= 64170 or not project:
        raise RuntimeError('Explicit valid base port and project required')
    marker = path / '.compose-ready'
    if marker.is_symlink() or not marker.is_file() or json.loads(marker.read_text()) != {'base': int(base), 'project': project, 'path': str(path)}:
        raise RuntimeError('State ownership marker mismatch')
    env.update(CAX_COMPOSE_DIR=str(path), CAX_COMPOSE_UID=str(os.getuid()), CAX_COMPOSE_GID=str(os.getgid()))
    n = int(base)
    for name, offset in [('PORTAL',0),('GATEWAY',1),('AGENCY_A',2),('AGENCY_B',3),('AGENCY_C',4),('AGENCY_D',5),('FIXTURE',9),('REVIEWER_A',20),('REVIEWER_B',21),('REVIEWER_C',22),('REVIEWER_D',23)]:
        env['CAX_'+name+'_PORT'] = str(n+offset)
    manifest = path/'config/config.jws'
    payload = manifest.read_text().split('.')[1]
    document = json.loads(base64.urlsafe_b64decode(payload+'='*(-len(payload)%4)))
    if document.get('version') != '3.0.0' or len(document.get('catalog',{}).get('bundles',[])) != 2:
        raise RuntimeError('Expected existing signed v3 two-bundle fixture')
    if document.get('mode') != 'local':
        raise RuntimeError('Only local synthetic deployments are supported')
    issuer = (document.get('upstream') or {}).get('issuer') if document.get('csp_id') == 'logingov' else document.get('idme_issuer')
    parsed = urlparse(issuer or '')
    try:
        local = ipaddress.ip_address(parsed.hostname or '').is_loopback
    except ValueError:
        local = parsed.hostname == 'localhost' or (parsed.hostname or '').endswith('.localhost')
    if parsed.scheme not in ('http', 'https') or not local:
        raise RuntimeError('Only a local synthetic issuer is supported')
    # This verifies signature, expiry, reviewer origins and ownership before use.
    inspect = run(['go','run','./cmd/devsetup','--inspect-reviewer','--keys-dir',str(path/'keys'), '--manifest-file',str(manifest)], env=env)
    if inspect.stdout.strip() != 'enabled':
        raise RuntimeError('Signed v3 reviewer capability unavailable')
    volume = project+'_postgres'
    info = json.loads(run(['docker','volume','inspect',volume],env=env).stdout)[0]
    if info.get('Labels',{}).get('com.docker.compose.project') != project or info.get('Labels',{}).get('com.docker.compose.volume') != 'postgres':
        raise RuntimeError('Volume ownership mismatch')
    running = run(['docker','ps','--filter','label=com.docker.compose.project='+project,'--format','{{.ID}}'],env=env).stdout.strip()
    if running:
        raise RuntimeError('Project must be stopped before this test')
    containers = run(['docker','ps','-aq','--filter','label=com.docker.compose.project='+project],env=env).stdout.split()
    for cid in containers:
        data=json.loads(run(['docker','inspect',cid],env=env).stdout)[0]
        labels=data.get('Config',{}).get('Labels',{})
        if labels.get('com.docker.compose.service') == 'cax' and labels.get('org.cax.local.state') != str(path):
            raise RuntimeError('Container ownership mismatch')
    files = [manifest, path/'config.jws'] + sorted(p for folder in ('keys','layouts') for p in (path/folder).rglob('*') if p.is_file() and not p.is_symlink())
    def file_snapshot():
        return {str(p.relative_to(path)): hashlib.sha256(p.read_bytes()).hexdigest() for p in files}
    compose=['docker','compose','--profile','college','--parallel','1','--env-file','/dev/null','--project-directory',str(ROOT),'--project-name',project,'--file',str(ROOT/'deploy/compose.local.yaml'),'--file',str(ROOT/'deploy/compose.college.yaml'),'--file',str(ROOT/'deploy/compose.reviewer.yaml')]
    def snapshot():
        data={}
        for suffix in 'abcd':
            data[suffix]={}
            for table in TABLES:
                sql="select count(*),md5(coalesce(string_agg(row_to_json(t)::text,'' order by row_to_json(t)::text),'')) from "+table+" t"
                out=run(compose+['exec','-T','postgres','psql','-X','-At','-v','ON_ERROR_STOP=1','-U','cax_local_admin','-d','cax_agency_'+suffix,'-c',sql],env=env).stdout.strip()
                count,digest=out.split('|')
                if not count.isdecimal() or len(digest)!=32:
                    raise RuntimeError('Unexpected database digest result')
                data[suffix][table]=(int(count),digest)
        return data
    started = False
    try:
        # Start the existing images solely to read the populated database baseline.
        started=True
        run(compose+['up','-d','cax','postgres'],env=env)
        for _ in range(60):
            if run(compose+['exec','-T','postgres','pg_isready','-U','cax_local_admin','-d','postgres'],env=env,check=False).returncode == 0:
                break
            time.sleep(1)
        else:
            raise RuntimeError('Fixture database did not become ready')
        before_files=file_snapshot()
        before=snapshot()
        for table in ('requests','reviewer_identities','audit'):
            if sum(before[a][table][0] for a in before)==0:
                raise RuntimeError('Fixture lacks populated '+table)
        # Stop all owned containers without removing their persistent volume.
        run(['bash','scripts/compose-local.sh','down'],env=env)
        # Uses the normal launcher to validate ownership, rebuild current images,
        # start services, and exercise its readiness/isolation smoke test.
        run(['bash','scripts/compose-local.sh','up'],env=env)
        after=snapshot()
        if before_files != file_snapshot() or before != after:
            raise RuntimeError('Existing signed metadata, keys, or database rows changed')
        print('PASS: v3 signed metadata and key hashes unchanged; 44 agency table row counts and digests unchanged.')
        print('Populated fixture totals: '+', '.join(t+'='+str(sum(before[a][t][0] for a in before)) for t in ('accounts','requests','reviewer_identities','audit')))
    finally:
        if started:
            # No --volumes, no destroy, no deletion of owned state.
            result=run(['bash','scripts/compose-local.sh','down'],env=env,check=False)
            if result.returncode:
                raise RuntimeError('Could not stop the owned project; inspect it manually')


if __name__ == '__main__':
    try:
        main()
    except Exception as exc:
        print('Legacy Compose preservation check failed: '+str(exc),file=sys.stderr)
        sys.exit(1)
