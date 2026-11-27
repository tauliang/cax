#!/usr/bin/env python3
"""Role-filtered local operator entry point; no provider/DB secrets inherited."""
import os
from pathlib import Path
import shlex
import sys

root=Path(sys.argv[1])
if root.resolve()!=root or root.stat().st_mode & 0o777!=0o700:raise SystemExit('Unsafe local operator state')
allowed={'CAX_MODE','CAX_KEYS_DIR','CAX_CONFIG_FILE','CAX_CONFIG_SIGNER','CAX_SYNTHETIC_PROFILE'}|{'CAX_OPERATOR_TOKEN_'+s for s in 'ABCD'}
values={'PATH':os.environ['PATH']}
path=root/'local.env'
if path.is_symlink() or path.stat().st_mode & 0o077:raise SystemExit('Unsafe local operator environment')
for line in path.read_text().splitlines():
    parts=shlex.split(line)
    if parts:
        key,value=parts[-1].split('=',1)
        if key in allowed:values[key]=value
if (root/'local-project.jws').exists():values['CAX_LOCAL_PROJECT_FILE']=str(root/'local-project.jws')
os.execve(root/'bin/democtl',[str(root/'bin/democtl'),*sys.argv[2:]],values)
