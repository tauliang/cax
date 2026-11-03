#!/usr/bin/env python3
"""Upgrade a stopped, populated, explicitly owned v3 LOCAL fixture without deleting it.

Set CAX_COMPOSE_DIR, CAX_COMPOSE_BASE_PORT and CAX_COMPOSE_PROJECT. Use
--fixture-artifacts only for the documented local fixture build alternative.
Raw rows/credentials stay in memory; the report contains counts and digests only.
"""
import argparse
import base64
import copy
from datetime import datetime, timedelta
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time

ROOT = Path(__file__).resolve().parent.parent


def run(args, *, env, check=True):
    result = subprocess.run(args, cwd=ROOT, env=env, stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, text=True)
    if check and result.returncode:
        raise RuntimeError('Command failed: ' + args[0] + ' (private details suppressed)')
    return result


def expected_projection(table, rows, version):
    result = copy.deepcopy(rows)
    if table == 'grants':
        for row in result:
            if version < 3 and row['expires_at'] is None and row['state'] in ('active', 'suspended'):
                row['expires_at'] = (datetime.fromisoformat(row['updated_at'].replace('Z', '+00:00')) + timedelta(hours=24)).isoformat()
            for field in ('expires_at', 'updated_at', 'starts_at', 'review_due_at'):
                if row.get(field) is not None:
                    row[field] = datetime.fromisoformat(row[field].replace('Z', '+00:00')).isoformat()
    return result


def assert_projection(table, before, after, version):
    expected = expected_projection(table, before['rows'], version)
    actual = expected_projection(table, [{column: row[column] for column in before['columns']} for row in after], 6)
    canonical = lambda rows: sorted(json.dumps(row, sort_keys=True, separators=(',', ':')) for row in rows)
    if canonical(expected) != canonical(actual):
        raise RuntimeError('Existing row projection changed: ' + table)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--fixture-artifacts', action='store_true')
    parser.add_argument('--report', type=Path)
    args = parser.parse_args()
    env = os.environ.copy()
    raw, base, project = (env.get(key, '') for key in ('CAX_COMPOSE_DIR', 'CAX_COMPOSE_BASE_PORT', 'CAX_COMPOSE_PROJECT'))
    path = Path(raw)
    if not raw or path.is_symlink() or not path.is_dir() or path.resolve() != path:
        raise RuntimeError('Explicit canonical existing owned state directory required')
    if path.parent != ROOT or not path.name.startswith('var-') or path.stat().st_mode & 0o077:
        raise RuntimeError('State must be a private repository var-* directory')
    if not base.isdecimal() or not 1024 <= int(base) <= 64170 or not re.fullmatch(r'[a-z0-9][a-z0-9_-]{1,62}', project):
        raise RuntimeError('Explicit valid base port and project required')
    marker = path / '.compose-ready'
    if marker.is_symlink() or not marker.is_file() or json.loads(marker.read_text()) != {'base': int(base), 'project': project, 'path': str(path)}:
        raise RuntimeError('State ownership marker mismatch')
    env.update(CAX_COMPOSE_DIR=str(path), CAX_COMPOSE_UID=str(os.getuid()), CAX_COMPOSE_GID=str(os.getgid()), CAX_COMPOSE_RUN_ID='')
    for name, offset in [('PORTAL',0),('GATEWAY',1),('AGENCY_A',2),('AGENCY_B',3),('AGENCY_C',4),('AGENCY_D',5),('FIXTURE',9),('REVIEWER_A',20),('REVIEWER_B',21),('REVIEWER_C',22),('REVIEWER_D',23)]:
        env['CAX_'+name+'_PORT'] = str(int(base)+offset)
    manifest = path / 'config/config.jws'
    payload = manifest.read_text().split('.')[1]
    document = json.loads(base64.urlsafe_b64decode(payload+'='*(-len(payload)%4)))
    if document.get('version') != '3.0.0' or len(document.get('catalog',{}).get('bundles',[])) != 2:
        raise RuntimeError('Expected retained v3 two-bundle fixture')
    launcher = ['bash','scripts/compose-local.sh']
    # Signature, time, fixture profile, exact resources and volume-user checks.
    run(launcher+['legacy-inspect'], env=env)
    spec = importlib.util.spec_from_file_location('legacy_owner', ROOT/'scripts/compose-legacy.py')
    legacy = importlib.util.module_from_spec(spec); spec.loader.exec_module(legacy)
    state = legacy.validate(path)
    if any(container['running'] for container in state['containers']):
        raise RuntimeError('Fixture must be stopped before the check')
    files = [manifest, path/'config.jws'] + sorted(p for folder in ('keys','layouts') for p in (path/folder).rglob('*') if p.is_file() and not p.is_symlink())
    def file_snapshot():
        return {str(p.relative_to(path)): hashlib.sha256(p.read_bytes()).hexdigest() for p in files}
    before_files = file_snapshot()
    compose = ['docker','compose','--profile','college','--parallel','1','--env-file','/dev/null','--project-directory',str(ROOT),'--project-name',project]
    for overlay in ('local','college','reviewer','legacy'):
        compose += ['--file',str(ROOT/'deploy'/('compose.'+overlay+'.yaml'))]
    def sql(suffix, statement):
        return run(compose+['exec','-T','postgres','psql','-X','-At','-v','ON_ERROR_STOP=1','-U','cax_local_admin','-d','cax_agency_'+suffix,'-c',statement],env=env).stdout.strip()
    def snapshot():
        data = {}
        for suffix in 'abcd':
            tables = sql(suffix,"SELECT table_name FROM information_schema.tables WHERE table_schema='public' AND table_type='BASE TABLE' ORDER BY table_name").splitlines()
            data[suffix] = {}
            for table in tables:
                if not re.fullmatch('[a-z_]+', table): raise RuntimeError('Unexpected database identifier')
                columns = sql(suffix,"SELECT column_name FROM information_schema.columns WHERE table_schema='public' AND table_name='"+table+"' ORDER BY ordinal_position").splitlines()
                rows = json.loads(sql(suffix,"SELECT coalesce(json_agg(t),'[]'::json) FROM "+table+' t'))
                data[suffix][table] = {'columns':columns, 'rows':rows}
        return data
    def check(before, after):
        for suffix, tables in before.items():
            version = max((row['version'] for row in tables['agency_schema_version']['rows']), default=0)
            for table, baseline in tables.items():
                if table != 'agency_schema_version':
                    assert_projection(table, baseline, after[suffix][table]['rows'], version)
            if sql(suffix,'SELECT array_agg(version ORDER BY version) FROM agency_schema_version') != '{1,2,3,4,5,6}':
                raise RuntimeError('Migration versions missing or duplicated')
            for table in set(after[suffix]) - set(tables):
                if after[suffix][table]['rows']:
                    raise RuntimeError('New migration table unexpectedly populated: ' + table)
            agency = 'agency-' + suffix
            if sql(suffix,"SELECT agency_id FROM agency_metadata WHERE singleton") != agency:
                raise RuntimeError('Trusted agency identity pin mismatch')
            if version < 2 and sql(suffix,"SELECT bool_and(version=1 AND prompt_version=0 AND prompt='' AND response='') FROM requests") not in ('t',''):
                raise RuntimeError('Legacy request defaults changed')
            if version < 3 and sql(suffix,"SELECT bool_and(version=1 AND approval_version=1 AND review_due_at IS NULL AND starts_at IS NOT DISTINCT FROM LEAST(updated_at,expires_at-interval '1 microsecond')) FROM grants WHERE expires_at IS NOT NULL") not in ('t',''):
                raise RuntimeError('Legacy grant defaults or original schedule changed')
            if version < 3 and sql(suffix,"SELECT count(*) FROM grants WHERE expires_at IS NULL AND starts_at IS NOT NULL") != '0':
                raise RuntimeError('Terminal null schedule changed')
    def checkpoint(stage, data):
        if args.report:
            args.report.write_text(json.dumps({'stage':stage, **data},indent=2)+'\n')
        print('Legacy preservation stage: '+stage, flush=True)
    started = False
    report = None
    try:
        started = True
        # No agency writer starts until the baseline has been read. Existing
        # runtime images only; no build or image pull during baseline capture.
        run(compose+['up','-d','--no-build','--pull','never','cax','postgres'],env=env)
        for _ in range(60):
            if run(compose+['exec','-T','postgres','pg_isready','-U','cax_local_admin','-d','postgres'],env=env,check=False).returncode == 0: break
            time.sleep(1)
        else: raise RuntimeError('Fixture database readiness timed out')
        before = snapshot()
        for table in ('requests','reviewer_identities','audit','grants'):
            if sum(len(before[s][table]['rows']) for s in before) == 0: raise RuntimeError('Fixture lacks populated '+table)
        checkpoint('baseline_captured', {'agency_counts':{s:{t:len(v['rows']) for t,v in tables.items()} for s,tables in before.items()},'baseline_sha256':hashlib.sha256(json.dumps(before,sort_keys=True).encode()).hexdigest()})
        run(launcher+['legacy-stop'],env=env)
        upgrade = launcher+['legacy-up']+(['--fixture-artifacts'] if args.fixture_artifacts else [])
        run(upgrade,env=env)
        after = snapshot(); check(before, after)
        checkpoint('first_upgrade_projection_verified', {'schema_version':6})
        if before_files != file_snapshot(): raise RuntimeError('Signed metadata or key bytes changed')
        run(launcher+['legacy-stop'],env=env)
        run(upgrade,env=env)
        restarted = snapshot(); check(before, restarted)
        if after != restarted: raise RuntimeError('Second startup changed durable state')
        if before_files != file_snapshot(): raise RuntimeError('Restart changed signed metadata or keys')
        report = {'scope':'signed local synthetic fixture','provider':document['csp_id'],'baseline_schema_versions':{s:max((row['version'] for row in tables['agency_schema_version']['rows']),default=0) for s,tables in before.items()},'manifest_version':'3.0.0','bundles':2,'build_mode':'fixture-artifacts' if args.fixture_artifacts else 'standard','existing_column_projection_preserved':True,'legacy_null_expiry_anchor':'original updated_at + 24 hours for active/suspended only','new_schema_version':6,'trusted_agency_ids_pinned':True,'restart_idempotent':True,'metadata_keys_layout_hashes_unchanged':True,'agency_counts':{s:{t:len(v['rows']) for t,v in tables.items()} for s,tables in before.items()},'projection_sha256':hashlib.sha256(json.dumps(before,sort_keys=True).encode()).hexdigest()}
    finally:
        if started:
            run(launcher+['legacy-stop'],env=env)
    report['owned_project_stopped'] = True
    if args.report: args.report.write_text(json.dumps(report,indent=2)+'\n')
    print(json.dumps(report,sort_keys=True))


if __name__ == '__main__':
    try: main()
    except Exception as exc:
        print('Legacy Compose preservation check failed: '+str(exc),file=sys.stderr)
        sys.exit(1)
