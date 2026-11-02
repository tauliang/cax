#!/usr/bin/env python3
"""Build an explicit local-fixture, artifact-only Docker context."""
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import signal
import subprocess
import sys

repo=Path(__file__).resolve().parents[1]
sys.path.insert(0,str(repo/'tests/failure'))
from supervisor import Stack,Children,Cancellation
spec=importlib.util.spec_from_file_location('artifact_ownership',repo/'scripts/compose-ownership.py')
own=importlib.util.module_from_spec(spec);spec.loader.exec_module(own)

class Builder:
    run_setup=Stack.run_setup
    def __init__(self,root):self.group=Children(root);self.cancellation=Cancellation()


def main():
    root=Path(os.environ['CAX_COMPOSE_DIR'])
    legacy=sys.argv[1:]==['--legacy-fixture']
    if sys.argv[1:] and not legacy:raise ValueError('Unknown artifact build option')
    if legacy:
        # Build-only exception: independent legacy verification proves current
        # signed local fixture metadata and exact retained resource boundaries.
        # It never creates/adopts a marker or enables reset/scenario controls.
        subprocess.run(['python3',str(repo/'scripts/compose-legacy.py'),'verify'],check=True,stdout=subprocess.DEVNULL,timeout=60)
        project={'profile':'fixture','run_id':'legacy-build-only:'+os.environ['CAX_COMPOSE_PROJECT']}
    else:
        project=own.marker(root)
        if project['profile']!='fixture':raise ValueError('Artifact build requires a signed local fixture marker')
        result=subprocess.run([str(root/'bin/devsetup'),'--inspect-local','--keys-dir',str(root/'keys'),'--manifest-file',str(root/'config.jws')],env={'PATH':os.environ['PATH']},capture_output=True,text=True,check=True,timeout=10)
        if json.loads(result.stdout)['profile']!='fixture':raise ValueError('Fixture metadata required')
    architecture={'aarch64':'arm64','arm64':'arm64','x86_64':'amd64','amd64':'amd64'}.get(own.docker('info','--format','{{.Architecture}}'))
    if architecture is None:raise ValueError('Unsupported Docker architecture')
    env={key:os.environ[key] for key in ('PATH','HOME','TMPDIR') if key in os.environ}
    env.update(GOCACHE='/tmp/cax-go-cache',CGO_ENABLED='0',GOOS='linux',GOARCH=architecture,FORCE_COLOR='0')
    builder=Builder(root)
    signal.signal(signal.SIGTERM,builder.cancellation.signal);signal.signal(signal.SIGINT,builder.cancellation.signal)
    binaries=root/'artifact-bin';binaries.mkdir(mode=0o700,exist_ok=True)
    try:
        for service in ('cax','gateway','fixture-idp','mock-agency','democtl'):
            builder.run_setup('linux-'+service,['go','build','-trimpath','-o',str(binaries/service),'./cmd/'+service],env,timeout=180)
        for ui in ('web','agency-web'):
            builder.run_setup('artifact-'+ui,['npm','--prefix',ui,'run','build'],{**env,'CAX_BUILD_OUT_DIR':str(root/'assets'/ui)},timeout=120)
    finally:builder.group.close()
    target=root/'build-context'
    if target.exists():
        if target.is_symlink() or (target/'.artifact-owner').read_text()!=project['run_id']:raise ValueError('Unknown artifact context')
        shutil.rmtree(target)
    target.mkdir(mode=0o700)
    (target/'.artifact-owner').write_text(project['run_id'])
    (target/'bin').mkdir(mode=0o700)
    for service in ('cax','gateway','fixture-idp','mock-agency','democtl'):
        if (binaries/service).is_symlink():raise ValueError('Unsafe binary artifact')
        shutil.copy2(binaries/service,target/'bin'/service)
    for ui in ('web','agency-web'):
        source=root/'assets'/ui
        if any(p.is_symlink() for p in source.rglob('*')):raise ValueError('Unsafe UI artifact')
        shutil.copytree(source,target/'assets'/ui)
    # Only these non-secret public artifacts become image layers. Their parent
    # project/context remains 0700 on the host; image readers are non-root.
    for path in [*list((target/'bin').rglob('*')),*list((target/'assets').rglob('*')),target/'bin',target/'assets']:
        path.chmod(0o755 if path.is_dir() or path.parent==target/'bin' else 0o644)
    shutil.copy2(repo/'deploy/Dockerfile.artifacts',target/'Dockerfile')
    (target/'.dockerignore').write_text('**\n!Dockerfile\n!bin/cax\n!bin/gateway\n!bin/fixture-idp\n!bin/mock-agency\n!bin/democtl\n!assets/web/index.html\n!assets/web/assets/*.js\n!assets/web/assets/*.css\n!assets/web/assets/*.gz\n!assets/agency-web/index.html\n!assets/agency-web/assets/*.js\n!assets/agency-web/assets/*.css\n')
    hashes={str(p.relative_to(target)):hashlib.sha256(p.read_bytes()).hexdigest() for p in target.rglob('*') if p.is_file() and p.name!='.artifact-owner'}
    (root/'artifact-build.json').write_text(json.dumps({'mode':'explicit-legacy-local-fixture-artifacts' if legacy else 'explicit-local-fixture-artifacts','go_version':subprocess.check_output(['go','version'],env=env,text=True).strip(),'goos':'linux','goarch':architecture,'cgo_enabled':False,'files_sha256':hashes,'system_ca_required':False,'system_ca_scope':'local fixture upstream is HTTP; internal mTLS uses explicitly mounted pinned roots'},indent=2)+'\n')

if __name__=='__main__':
    os.umask(0o077)
    try:main()
    except Exception:
        print('Fixture artifact build rejected or failed; private project state is retained.',file=sys.stderr)
        raise SystemExit(1)
