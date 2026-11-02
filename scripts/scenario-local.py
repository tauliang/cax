#!/usr/bin/env python3
"""Authenticated stopped-project inspection/destruction; never implicit reset."""
import argparse
import fcntl
import importlib.util
import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import sys

repo=Path(__file__).resolve().parents[1]
spec=importlib.util.spec_from_file_location('native_local',repo/'scripts/native-local.py')
native=importlib.util.module_from_spec(spec);spec.loader.exec_module(native)


def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('action',choices=['plan','inspect','status','reset','destroy'])
    parser.add_argument('--root',type=Path,required=True)
    parser.add_argument('--confirm')
    args=parser.parse_args()
    if not args.root.exists():raise ValueError('Unknown project')
    root=native.private_root(args.root)
    if any(path.is_symlink() for path in root.rglob('*')):raise ValueError('Project contains unsafe symlink')
    values={'PATH':os.environ['PATH']}
    path=root/'local.env'
    if path.is_symlink() or path.stat().st_mode & 0o077:raise ValueError('Unsafe operator environment')
    for line in path.read_text().splitlines():
        parts=shlex.split(line)
        if parts:
            key,value=parts[-1].split('=',1)
            if key in ['CAX_OPERATOR_TOKEN_'+s for s in 'ABCD']:values[key]=value
    result=subprocess.run([str(root/'bin/devsetup'),'--project-action','inspect','--keys-dir',str(root/'keys'),'--manifest-file',str(root/'config.jws')],env=values,capture_output=True,text=True,timeout=10)
    if result.returncode:raise ValueError('Signed marker/operator authentication rejected')
    project=json.loads(result.stdout)
    if project['root']!=str(root):raise ValueError('Project root mismatch')
    if args.action in ('reset','destroy'):
        if project['profile']!='fixture' or args.confirm!=project['project'] or project['resources']:raise ValueError('Explicit owned fixture project confirmation required')
        with os.fdopen(os.open(root/'.native.lock',os.O_RDWR|os.O_NOFOLLOW),'w') as lock:
            fcntl.flock(lock,fcntl.LOCK_EX|fcntl.LOCK_NB)
            native.reject_running(root)
            if any(path.is_symlink() for path in root.rglob('*')):raise ValueError('Project contains unsafe symlink')
            shutil.rmtree(root)
        print(json.dumps({'destroyed':project['project'],'provider_accounts_unchanged':True}))
    else:
        print(json.dumps({'version':'1.0.0','project':project['project'],'profile':project['profile'],'effect':'reset/destroy removes this stopped synthetic project state, keys and database only; explicit confirmation required'}))

if __name__=='__main__':
    os.umask(0o077)
    try:main()
    except Exception:
        print('Local project operation rejected; existing state and unresolved resources are preserved.',file=sys.stderr)
        raise SystemExit(1)
