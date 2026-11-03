#!/usr/bin/env python3
"""Explicit non-destructive compatibility. Never creates a managed marker."""
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import tempfile

repo=Path(__file__).resolve().parents[1]
spec=importlib.util.spec_from_file_location('owned_compose',repo/'scripts/compose-ownership.py')
own=importlib.util.module_from_spec(spec);spec.loader.exec_module(own)


def validate(root):
    name=os.environ['CAX_COMPOSE_PROJECT']
    if (root/'local-project.jws').exists():raise ValueError('Managed project cannot use legacy compatibility')
    ready=json.loads((root/'.compose-ready').read_text())
    if ready!={'path':str(root),'project':name,'base':int(os.environ['CAX_COMPOSE_BASE_PORT'])}:raise ValueError('Legacy identity mismatch')
    state=own.snapshot(name,False)
    normalized=json.loads(json.dumps(state))
    for key in ('containers','networks','volumes'):
        for resource in normalized[key]:
            labels=resource.get('labels' if key=='containers' else 'Labels') or {}
            if labels.get('com.docker.compose.project')!=name or labels.get('org.cax.local.run'):raise ValueError('Unknown legacy resource')
            if key=='containers' and labels.get('com.docker.compose.service')=='cax' and labels.get('org.cax.local.state')!=str(root):raise ValueError('Foreign legacy portal')
            labels.update({'org.cax.local.state':str(root),'org.cax.local.run':'legacy-unmanaged'})
            resource['labels' if key=='containers' else 'Labels']=labels
    project={'root':str(root),'project':name,'run_id':'legacy-unmanaged','resources':[]}
    own.validate(project,normalized,True)
    own.check_volume_users(project,state)
    return state


def prepare_recreation(root):
    # A rebuilt holder may receive a new container ID. Remove only verified,
    # stopped dependent containers before that replacement so none can retain
    # an obsolete shared-network ID. Volumes, keys and holder remain intact.
    state = validate(root)
    if any(container['running'] for container in state['containers']):
        raise ValueError('Stop the legacy project before rebuilding')
    for container in state['containers']:
        if container['labels'].get('com.docker.compose.service') != 'cax':
            own.docker('container', 'rm', container['id'])


def main():
    root=Path(os.environ['CAX_COMPOSE_DIR'])
    action=sys.argv[1]
    state=validate(root)
    # Compile in a disposable directory, never shared bin or retained legacy
    # state. Inspection is read-only for the project even on its first use.
    with tempfile.TemporaryDirectory(prefix='cax-legacy-inspect-') as temp:
        binary=str(Path(temp)/'devsetup')
        env={key:os.environ[key] for key in ('PATH','HOME','TMPDIR') if key in os.environ};env['GOCACHE']='/tmp/cax-go-cache'
        subprocess.run(['go','build','-trimpath','-o',binary,'./cmd/devsetup'],cwd=repo,env=env,check=True,stdout=subprocess.DEVNULL)
        result=subprocess.run([binary,'--inspect-local','--keys-dir',str(root/'keys'),'--manifest-file',str(root/'config/config.jws')],env={'PATH':os.environ['PATH']},capture_output=True,text=True,check=True)
        profile=json.loads(result.stdout)
        if profile['profile']!='fixture':raise ValueError('Legacy compatibility requires signed local fixture metadata')
        if action=='reviewer':
            print('enabled' if profile['reviewers'] else 'disabled');return
        if action=='verify':return
        if action=='prepare-recreation':
            prepare_recreation(root);return
        if action=='legacy-inspect':
            model=subprocess.run(['bash',str(repo/'scripts/compose-runtime.sh'),'legacy-model-verified'],env={**os.environ,'CAX_COMPOSE_RUN_ID':''},capture_output=True,text=True,check=True)
            print(model.stdout.strip());return
        if action=='legacy-stop':
            for container in state['containers']:
                if container['running']:own.docker('container','stop','--time','10',container['id'])
            state=validate(root)
        elif action=='legacy-up':
            if any(container['running'] for container in state['containers']):raise ValueError('Stop the legacy project before rebuilding')
            childenv={**os.environ,'CAX_LEGACY_INSPECTOR':binary,'CAX_LEGACY_REVIEWERS':'enabled' if profile['reviewers'] else 'disabled','CAX_COMPOSE_RUN_ID':''}
            subprocess.run(['bash',str(repo/'scripts/compose-runtime.sh'),'legacy-start-verified'],env=childenv,check=True)
            state=validate(root)
        elif action!='legacy-inspect':raise ValueError('Unknown legacy operation')
    print(json.dumps({'project':os.environ['CAX_COMPOSE_PROJECT'],'profile':'legacy-unsigned-fixture','running':sum(c['running'] for c in state['containers']),'managed':False,'reset_available':False}))

if __name__=='__main__':
    try:main()
    except Exception:
        print('Legacy operation rejected; retained state, keys and volumes are preserved.',file=sys.stderr)
        raise SystemExit(1)
