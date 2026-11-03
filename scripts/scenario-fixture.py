#!/usr/bin/env python3
"""Unattended owned fixture exercise, including explicit stopped-project reset."""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import sys
import tempfile
import shutil
import time
import uuid

REPO=Path(__file__).resolve().parents[1]
sys.path.insert(0,str(REPO/'tests/failure'))
from supervisor import Cancellation, short_temp_parent
CANCEL=Cancellation()
POSTGRES='postgres:17@sha256:d74eeac9a635390a49bc21bd49fccd973de707e2a53a76ac49b552b8712ec46f'


def run(command,env=None,log=None,check=True,timeout=900):
    # Reserve the direct helper PID until all required group signalling has
    # finished. A timed-out npm/Compose helper cannot leave untracked children.
    sys.path.insert(0,str(REPO/'tests/failure'))
    from supervisor import Children,wait_setup_exit
    temporary=Path(tempfile.mkdtemp(prefix='cax-fixture-command-',dir=short_temp_parent()))
    group=Children(temporary)
    capture=None
    try:
        if log is None:
            capture=(temporary/'output').open('w')
        child=group.start('command',command,env or dict(os.environ),stdout=log or capture,process_group=True)
        try:code=wait_setup_exit(child,timeout)
        except BaseException:
            CANCEL.starting=True
            group.stop('command',terminate_group=True)
            raise
        child.wait(timeout=group.grace)
        if capture:capture.close()
        result=subprocess.CompletedProcess(command,code,(temporary/'output').read_text() if capture else '')
        if check and code:raise RuntimeError('Owned fixture command failed; inspect private run log')
        return result
    finally:
        group.close()
        if capture and not capture.closed:capture.close()
        shutil.rmtree(temporary)


def docker(*args):return run(['docker',*args],timeout=30).stdout.strip()


def assets():
    return {str(p.relative_to(REPO)):{'sha256':hashlib.sha256(p.read_bytes()).hexdigest(),'mtime_ns':p.stat().st_mtime_ns} for ui in ('web','agency-web') for p in (REPO/ui/'dist').rglob('*') if p.is_file()}


def source():
    names=run(['git','ls-files','--cached','--others','--exclude-standard']).stdout.splitlines()
    roots=('cmd/','internal/','scripts/','tests/','deploy/','api/','web/','agency-web/')
    extensions={'.go','.py','.sh','.ts','.tsx','.json','.yaml','.yml','.mod','.sum','.mjs','.html','.css','.rego','.sql','.svg'}
    hashes={name:hashlib.sha256((REPO/name).read_bytes()).hexdigest() for name in sorted(set(names)) if (REPO/name).is_file() and ((name.startswith(roots) and (Path(name).suffix in extensions or Path(name).name.startswith('Dockerfile'))) or name in ('go.mod','go.sum','.dockerignore','.gitignore','Makefile'))}
    return {'files':hashes,'aggregate':hashlib.sha256(json.dumps(hashes,sort_keys=True,separators=(',',':')).encode()).hexdigest()}


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--mode',choices=['native','compose'],required=True)
    parser.add_argument('--root',type=Path,required=True)
    parser.add_argument('--project',required=True)
    parser.add_argument('--base',type=int,required=True)
    parser.add_argument('--pgport',type=int,default=59437)
    parser.add_argument('--evidence',type=Path,required=True)
    parser.add_argument('--fixture-artifacts',action='store_true')
    parser.add_argument('--exercise-reset',action='store_true',required=True)
    args=parser.parse_args();os.umask(0o077)
    CANCEL.starting=False
    signal.signal(signal.SIGTERM,CANCEL.signal);signal.signal(signal.SIGINT,CANCEL.signal)
    if args.root.exists() or args.root.is_symlink() or args.root.resolve()!=args.root:raise ValueError('A new canonical private root is required; existing state is preserved')
    if args.mode=='compose' and (args.root.parent!=REPO or not args.root.name.startswith('var-')):raise ValueError('Compose requires a new ignored repository var-* root')
    args.evidence.mkdir(mode=0o700)
    for offset in list(range(6))+[9,20,21,22,23]+(list(range(1360,1366)) if args.mode=='native' else []):
        with socket.socket() as probe:
            probe.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
            probe.bind(('127.0.0.1',args.base+offset))
    before=assets();provenance=source()
    evidence={'date_utc':time.strftime('%Y-%m-%dT%H:%M:%SZ',time.gmtime()),'commit':run(['git','rev-parse','HEAD']).stdout.strip(),'source':provenance,'profile':'synthetic-validated-v1','mode':args.mode,'project':args.project,'human_real_provider':'not exercised','compose_build_mode':'fixture-artifacts' if args.fixture_artifacts else 'standard-multistage','checks':{}}
    sentinel='cax-t14-sentinel-'+uuid.uuid4().hex
    nonce=uuid.uuid4().hex
    process=None;stack=None;compose_started=False;cleanup_complete=False;sentinel_created=False
    baseenv={key:os.environ[key] for key in ('PATH','HOME','TMPDIR','PLAYWRIGHT_CHANNEL') if key in os.environ}
    baseenv['FORCE_COLOR']='0'
    env={**baseenv,'CAX_COMPOSE_DIR':str(args.root),'CAX_COMPOSE_PROJECT':args.project,'CAX_COMPOSE_BASE_PORT':str(args.base),'CAX_COMPOSE_FIXTURE_ARTIFACTS':'true' if args.fixture_artifacts else '', 'CAX_PROVIDER':'synthetic','CAX_SYNTHETIC_PROFILE':'synthetic-validated-v1'}
    try:
        sentinel_created=True  # Unique creation intent; cleanup still verifies its label.
        docker('volume','create','--label','org.cax.test.run='+nonce,sentinel)
        docker('run','--rm','--network','none','--entrypoint','/bin/sh','--mount','type=volume,src='+sentinel+',dst=/sentinel',POSTGRES,'-c','printf %s '+nonce+' > /sentinel/unchanged')
        sentinel_before=json.loads(docker('volume','inspect',sentinel))
        process=subprocess.Popen(['sleep','600'])
        with (args.evidence/'runtime.log').open('w') as log:
            if args.mode=='native':
                spec=importlib.util.spec_from_file_location('native_fixture',REPO/'scripts/native-local.py');native=importlib.util.module_from_spec(spec);spec.loader.exec_module(native)
                CANCEL.starting=True
                stack=native.NativeStack(args.root,args.base,args.pgport,'synthetic','synthetic-validated-v1',CANCEL,args.project)
                CANCEL.starting=False;CANCEL.check()
                command=['python3','scripts/scenario-local.py','destroy','--root',str(args.root),'--confirm',args.project]
            else:
                compose_started=True
                run(['bash','scripts/compose-local.sh','up']+(['--fixture-artifacts'] if args.fixture_artifacts else []),env,log)
                if args.fixture_artifacts:
                    evidence['artifact_build']=json.loads((args.root/'artifact-build.json').read_text())
                command=['bash','scripts/compose-local.sh','destroy','--confirm',args.project]
            rejected=run(command,env,log,False)
            if rejected.returncode==0:raise RuntimeError('Running project reset was accepted')
            evidence['checks']['running_reset_refused']=True
            if process.poll() is not None:raise RuntimeError('Unrelated native process was stopped')
            if args.mode=='compose':
                collision=args.project+'-unknown-volume'
                docker('volume','create','--label','com.docker.compose.project='+args.project,'--label','org.cax.test.run='+nonce,collision)
                try:
                    if run(['bash','scripts/compose-local.sh','status'],env,log,False).returncode==0:raise RuntimeError('Unknown volume ownership was accepted')
                    evidence['checks']['unknown_volume_refused']=True
                finally:
                    if json.loads(docker('volume','inspect',collision))[0]['Labels'].get('org.cax.test.run')==nonce:docker('volume','rm',collision)
            browserenv={**baseenv,'CAX_SCENARIO_FIXTURE':'1','CAX_FULLSTACK_URL':f'http://cax.localhost:{args.base}','CAX_SCENARIO_ISSUER':f'http://127.0.0.1:{args.base+9}/synthetic','CAX_DEMOCTL':str(args.root/'democtl'),'CAX_SCENARIO_TEST_OUTPUT':str(args.evidence/'playwright')}
            with (args.evidence/'browser.log').open('w') as browserlog:
                run(['npm','--prefix','web','exec','--','playwright','test','--config','web/playwright.scenarios.config.ts'],browserenv,browserlog)
            evidence['checks']['named_scenarios_browser']=True
            if stack:stack.close()
            else:run(['bash','scripts/compose-local.sh','down'],env,log)
            wrong=(['python3','scripts/scenario-local.py','destroy','--root',str(args.root),'--confirm','wrong-project'] if stack else ['bash','scripts/compose-local.sh','destroy','--confirm','wrong-project'])
            if run(wrong,env,log,False).returncode==0:raise RuntimeError('Unknown project confirmation was accepted')
            evidence['checks']['wrong_confirmation_refused']=True
            run(command,env,log)
            if args.root.exists():raise RuntimeError('Owned stopped reset incomplete')
            cleanup_complete=True
            evidence['checks']['explicit_stopped_reset']=True
            if assets()!=before:raise RuntimeError('Shared UI build output changed')
            evidence['checks']['shared_assets_bytes_and_mtimes_unchanged']=True
            if process.poll() is not None:raise RuntimeError('Unrelated native process was stopped')
            if json.loads(docker('volume','inspect',sentinel))!=sentinel_before:raise RuntimeError('Unrelated volume changed')
            if docker('run','--rm','--network','none','--entrypoint','/bin/sh','--mount','type=volume,src='+sentinel+',dst=/sentinel',POSTGRES,'-c','cat /sentinel/unchanged')!=nonce:raise RuntimeError('Sentinel volume contents changed')
            evidence['checks']['unrelated_process_and_volume_untouched']=True
    finally:
        CANCEL.starting=True
        errors=[]
        # Every acquired resource gets an independent cleanup attempt. Failure
        # never grants permission to delete the project or somebody else's state.
        try:
            if stack and not stack.closed:stack.close()
        except BaseException as error:errors.append('native:'+type(error).__name__)
        try:
            if compose_started and not cleanup_complete and args.root.exists():
                with (args.evidence/'cleanup.log').open('w') as log:
                    result=run(['bash','scripts/compose-local.sh','down'],env,log,False)
                    evidence['cleanup_after_failure']='stopped retained project' if result.returncode==0 else 'unresolved state retained'
        except BaseException as error:errors.append('compose:'+type(error).__name__)
        try:
            if process and process.poll() is None:process.terminate();process.wait(timeout=5)
        except BaseException as error:errors.append('sentinel-process:'+type(error).__name__)
        try:
            if sentinel_created:
                info=json.loads(docker('volume','inspect',sentinel))[0]
                if info['Labels'].get('org.cax.test.run')!=nonce:raise ValueError('Sentinel ownership changed')
                docker('volume','rm',sentinel)
        except BaseException as error:errors.append('sentinel-volume:'+type(error).__name__)
        evidence['cleanup_complete']=cleanup_complete and not errors
        evidence['cleanup_errors']=errors
        (args.evidence/'provenance.json').write_text(json.dumps(evidence,indent=2)+'\n')
        if errors:raise RuntimeError('Owned cleanup unresolved; inspect private evidence')
    print(json.dumps({'mode':args.mode,'checks':evidence['checks'],'cleanup_complete':cleanup_complete}))

if __name__=='__main__':
    try:main()
    except (Exception,KeyboardInterrupt):
        print('Owned fixture exercise failed; inspect its private evidence directory. Unresolved state is retained.',file=sys.stderr)
        raise SystemExit(1)
