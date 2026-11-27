#!/usr/bin/env python3
"""Foreground native launcher. Existing signed state is preserved, never reset."""
import fcntl
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import time

REPO=Path(__file__).resolve().parents[1]
sys.path.insert(0,str(REPO/'tests/failure'))
from supervisor import Stack, Children, Cancellation, StartupCancelled, load_env


def private_root(raw):
    root=Path(os.path.abspath(raw))
    if root.resolve()!=root:
        raise RuntimeError('Local state path contains a symlink')
    if not root.exists():
        root.mkdir(mode=0o700)
    info=root.lstat()
    if not root.is_dir() or info.st_mode & 0o777 != 0o700 or info.st_uid!=os.getuid():
        raise RuntimeError('Local state must be an owned private directory')
    return root


def reject_running(root):
    if any(path.is_symlink() for path in root.rglob('*')):
        raise RuntimeError('Local state contains a symlink')
    if not (root/'config.jws').is_file() and any(path.name!='.native.lock' for path in root.iterdir()):
        raise RuntimeError('Unknown existing private state; use a fresh project root')
    db=root/'postgres'
    if db.is_symlink():
        raise RuntimeError('Database path cannot be a symlink')
    if db.exists():
        status=subprocess.run(['pg_ctl','-D',str(db),'status'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=3).returncode
        if status!=3 or (db/'postmaster.pid').exists():
            raise RuntimeError('Existing database running or unresolved; refusing startup')
    # Compatibility with the former shell launcher: observation is only a
    # conservative refusal, never authorization to signal a recorded PID.
    for filename in ('processes.txt','ready.json'):
        path=root/filename
        if path.is_symlink():raise RuntimeError('Unsafe process record')
        if not path.exists():continue
        raw=path.read_text()
        if filename=='processes.txt':
            pids=[int(value) for value in raw.strip().split(',') if value]
        else:
            pids=[entry['pid'] for entry in json.loads(raw)['processes']]
        for pid in pids:
            if not isinstance(pid,int) or pid<=0:raise RuntimeError('Unresolved process record')
            try:os.kill(pid,0)
            except ProcessLookupError:continue
            raise RuntimeError('Recorded process still exists; refusing startup')


class NativeStack(Stack):
    def __init__(self,root,base,pgport,provider,synthetic,cancellation,project="",real_controls=False,claim_report_dir=None):
        self.root=private_root(root)
        self.base=base
        self.cancellation=cancellation
        self.db_started=self.db_acquiring=False
        self.db_owner=None
        self.closed=False
        self.group=Children(self.root)
        self.lock=None
        info=self.root.lstat()
        self.root_identity=(info.st_dev,info.st_ino,info.st_uid)
        reject_running(self.root)
        lockpath=self.root/'.native.lock'
        self.lock=os.fdopen(os.open(lockpath,os.O_RDWR|os.O_CREAT|os.O_NOFOLLOW,0o600),'w')
        try:
            fcntl.flock(self.lock,fcntl.LOCK_EX|fcntl.LOCK_NB)
            reject_running(self.root)
        except BaseException:
            self.lock.close()
            raise
        buildenv={key:os.environ[key] for key in ('PATH','HOME','TMPDIR') if key in os.environ}
        buildenv.update(GOCACHE='/tmp/cax-go-cache',CAX_LOCAL_DIR=str(self.root),CAX_PG_PORT=str(pgport),FORCE_COLOR='0')
        try:
            for relative in ('bin','assets','assets/web','assets/agency-web'):
                path=self.root/relative
                if path.is_symlink():raise RuntimeError('Build output cannot be a symlink')
                path.mkdir(mode=0o700,exist_ok=True)
            for name in ('devsetup','fixture-idp','gateway','cax','mock-agency','democtl'):
                if (self.root/'bin'/name).is_symlink():raise RuntimeError('Binary cannot be a symlink')
                self.run_setup('build-'+name,['go','build','-trimpath','-o',str(self.root/'bin'/name),'./cmd/'+name],buildenv)
            for ui in ('web','agency-web'):
                self.run_setup('build-'+ui,['npm','--prefix',ui,'run','build'],{**buildenv,'CAX_BUILD_OUT_DIR':str(self.root/'assets'/ui)},timeout=120)
            config=self.root/'config.jws'
            args=[str(self.root/'bin/devsetup'),'--keys-dir',str(self.root/'keys'),'--manifest-file',str(config)]
            if not config.exists():
                self.run_setup('metadata',args+['--local-fixture','--provider',provider,'--synthetic-profile',synthetic,'--base-port',str(base)]+(['--lifecycle-events','--verification-continuation'] if project else []),buildenv)
            else:
                self.run_setup('verify-metadata',args+['--inspect-reviewer'],buildenv)
            # Parse generated assignments; never execute a private shell file.
            for filename in ('local.env','database.env'):
                path=self.root/filename
                if path.exists() and (path.is_symlink() or path.stat().st_mode & 0o077):
                    raise RuntimeError('Unsafe local environment file')
            self.run_setup('database-initialize',['python3','scripts/dev-db.py'],{**buildenv,'CAX_DATABASE_PHASE':'initialize'})
            self.group.start('postgres',['postgres','-D',str(self.root/'postgres'),'-h','127.0.0.1','-p',str(pgport),'-k',str(self.root)],{'PATH':os.environ['PATH']})
            for _ in range(100):
                self.cancellation.check()
                if self.group.children['postgres'].poll() is not None:raise RuntimeError('Owned database startup failed')
                if subprocess.run(['pg_isready','-h','127.0.0.1','-p',str(pgport)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=2).returncode==0:break
                time.sleep(.05)
            else:raise RuntimeError('Owned database readiness failed')
            self.check_database_owner()
            if self.db_owner[0]!=self.group.children['postgres'].pid:raise RuntimeError('Database is not the acquired child')
            self.run_setup('database-provision',['python3','scripts/dev-db.py'],{**buildenv,'CAX_DATABASE_PHASE':'provision'})
            self.env=load_env(self.root)
            if self.env.get('CAX_MODE')!='local' or self.env.get('CAX_CONFIG_FILE')!=str(config) or self.env.get('CAX_KEYS_DIR')!=str(self.root/'keys'):
                raise RuntimeError('Environment is not bound to this local state')
            self.env.update(CAX_WEB_DIR=str(self.root/'assets/web'),CAX_REVIEWER_WEB_DIR=str(self.root/'assets/agency-web'))
            self.profile='fixture' if self.env.get('CAX_ALLOW_FIXTURE')=='true' else 'actual-provider'
            # Accept only the directory created for this specific real-sandbox run,
            # never an ambient or persisted local.env value.
            self.env.pop('LOGIN_GOV_CLAIM_REPORT_DIR',None)
            if claim_report_dir is not None:
                if self.profile!='actual-provider' or claim_report_dir.parent!=self.root:
                    raise RuntimeError('Claim report requires this owned real sandbox run')
                self.env['LOGIN_GOV_CLAIM_REPORT_DIR']=str(private_root(claim_report_dir))
            if os.environ.get('CAX_PERFORMANCE_METRICS') == 'true':
                if self.profile != 'fixture': raise RuntimeError('Performance metrics require a local fixture')
                self.env['CAX_PERFORMANCE_METRICS'] = 'true'
            if project:
                marker=self.root/'local-project.jws'
                projectargs=args+['--project-action','inspect' if marker.exists() else 'init','--project-name',project]
                if real_controls:projectargs+=['--project-real']
                if self.profile!='fixture' and not real_controls:raise RuntimeError('Actual provider controls require explicit agency-only opt-in')
                operatorenv={key:self.env[key] for key in ('PATH','CAX_OPERATOR_TOKEN_A','CAX_OPERATOR_TOKEN_B','CAX_OPERATOR_TOKEN_C','CAX_OPERATOR_TOKEN_D') if key in self.env}
                self.run_setup('project-marker',projectargs,operatorenv)
                self.env['CAX_LOCAL_PROJECT_FILE']=str(marker)
            elif (self.root/'local-project.jws').exists():
                self.env['CAX_LOCAL_PROJECT_FILE']=str(self.root/'local-project.jws')
            wrapper=self.root/'democtl'
            if wrapper.is_symlink():raise RuntimeError('Unsafe operator wrapper')
            import shlex
            if wrapper.exists():
                if not wrapper.is_file() or wrapper.stat().st_mode & 0o077:raise RuntimeError('Unsafe existing operator wrapper')
            else:
                wrapper.write_text('#!/bin/sh\nexec python3 '+shlex.quote(str(REPO/'scripts/local-operator.py'))+' '+shlex.quote(str(self.root))+' "$@"\n')
                wrapper.chmod(0o700)
            names=['fixture-idp'] if self.profile=='fixture' else []
            names+=['gateway']+['agency-'+s.lower() for s in 'ABCD' if 'CAX_AGENCY_'+s+'_DSN' in self.env]+['cax']
            for name in names:self.start(name)
            (self.root/'ready.json').write_text(json.dumps({'root':str(self.root),'base':base,'provider':self.profile,'processes':self.group.snapshot(self.cancellation.check)}))
        except BaseException as error:
            if isinstance(error, Exception) and not isinstance(error, StartupCancelled):
                name = next(reversed(self.group.children), None)
                if name is not None:
                    child = self.group.children[name]
                    code = child.returncode if name in self.group.groups else child.poll()
                    status = 'running' if code is None else f'exit {code}'
                    print(f'Last owned startup process: {name} ({status}, {type(error).__name__}).', file=sys.stderr)
            self.close()
            raise

    def close_database(self):
        # Only Children may signal the foreground process acquired above. PGDATA
        # and numeric PID observations never grant cleanup authority.
        if 'postgres' not in self.group.children:return
        if self.group.children['postgres'].poll() is None:raise RuntimeError('Owned database child remains running')
        db=self.check_database_root()
        status=subprocess.run(['pg_ctl','-D',str(db),'status'],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL,timeout=3).returncode
        if status!=3 or (db/'postmaster.pid').exists():raise RuntimeError('Database stop unresolved')

    def close(self):
        try:super().close()
        finally:
            if self.closed and self.lock is not None:
                self.lock.close();self.lock=None


def main():
    os.umask(0o077)
    cancellation=Cancellation()
    signal.signal(signal.SIGTERM,cancellation.signal)
    signal.signal(signal.SIGINT,cancellation.signal)
    try:
        stack=NativeStack(os.environ.get('CAX_LOCAL_DIR',str(REPO/'var')),int(os.environ.get('CAX_LOCAL_BASE_PORT','8080')),int(os.environ.get('CAX_PG_PORT','55432')),os.environ.get('CAX_PROVIDER','idme'),os.environ.get('CAX_SYNTHETIC_PROFILE',''),cancellation,os.environ.get('CAX_SCENARIO_PROJECT',''),os.environ.get('CAX_REAL_AGENCY_CONTROLS')=='true')
    except StartupCancelled:return
    except Exception:
        print('Local startup rejected or failed; private state and unresolved resources are retained.',file=sys.stderr)
        raise SystemExit(1)
    try:
        cancellation.starting=False;cancellation.check()
        print('Local CAX ready. Provider sign-in and simulation controls remain separate.',flush=True)
        while True:
            for name,child in stack.group.children.items():
                if not name.startswith('setup-') and child.poll() is not None:raise RuntimeError('Owned service stopped')
            time.sleep(.25)
    except (KeyboardInterrupt,StartupCancelled):pass
    finally:
        cancellation.starting=True
        stack.close()

if __name__=='__main__':main()
