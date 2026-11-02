#!/usr/bin/env python3
"""Serialize each project's setup/operation/destruction, never a global lock."""
import fcntl
import os
from pathlib import Path
import subprocess
import sys
import signal

repo=Path(__file__).resolve().parents[1]
sys.path.insert(0,str(repo/'tests/failure'))
from supervisor import Children,wait_setup_exit
root=Path(os.environ.get('CAX_COMPOSE_DIR',str(repo/'var-compose')))
try:
    if not root.is_absolute() or root.resolve()!=root or root.parent!=repo or not root.name.startswith('var-'):
        raise ValueError('Use a canonical ignored var-* state directory')
    action=sys.argv[1] if len(sys.argv)>1 else 'up'
    if not root.exists() and action in ('setup','build','up'):root.mkdir(mode=0o700)
    if not root.is_dir() or root.stat().st_mode & 0o777!=0o700 or root.stat().st_uid!=os.getuid():raise ValueError('Private owned root required')
    if not (root/'.compose-ready').is_file() and any(path.name!='.compose.lock' for path in root.iterdir()):raise ValueError('Unknown existing private state')
    lock=os.open(root/'.compose.lock',os.O_RDWR|os.O_CREAT|os.O_NOFOLLOW,0o600)
    with os.fdopen(lock,'w') as stream:
        fcntl.flock(stream,fcntl.LOCK_EX|fcntl.LOCK_NB)
        group=Children(root)
        def cancel(*_):raise KeyboardInterrupt
        signal.signal(signal.SIGTERM,cancel);signal.signal(signal.SIGINT,cancel)
        try:
            child=group.start('compose-operation',['bash',str(repo/'scripts/compose-runtime.sh'),*sys.argv[1:]],{**os.environ,'CAX_COMPOSE_DIR':str(root)},stdout=sys.stdout,process_group=True)
            try:
                code=wait_setup_exit(child,600)
                child.wait(timeout=group.grace)
            except BaseException:
                signal.signal(signal.SIGTERM,signal.SIG_IGN);signal.signal(signal.SIGINT,signal.SIG_IGN)
                group.stop('compose-operation',terminate_group=True)
                # Creation intent was explicit. Seal only resources whose full
                # run/root/project labels and mounts validate after settlement.
                if action in ('up','build') and (root/'local-project.jws').is_file():
                    subprocess.run(['python3',str(repo/'scripts/compose-ownership.py'),'seal'],env={**os.environ,'CAX_COMPOSE_DIR':str(root)},stdout=subprocess.DEVNULL,timeout=30)
                raise
        finally:
            signal.signal(signal.SIGTERM,signal.SIG_IGN);signal.signal(signal.SIGINT,signal.SIG_IGN)
            group.close()
    raise SystemExit(code)
except (ValueError,OSError,KeyboardInterrupt,subprocess.TimeoutExpired):
    print('Compose project path or operation lock rejected.',file=sys.stderr)
    raise SystemExit(1)
