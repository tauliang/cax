#!/usr/bin/env python3
"""Run the offline adapter kit in a newly owned disposable cluster; never reuse state."""
import argparse
import getpass
import importlib.util
import json
import os
from pathlib import Path
import shutil
import signal
import socket
import subprocess
import tempfile
import sys
sys.dont_write_bytecode = True
import time

REPO = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('cax_owned_supervisor', REPO / 'tests/failure/supervisor.py')
supervisor = importlib.util.module_from_spec(spec)
spec.loader.exec_module(supervisor)

def child_env(values):
    common = ('PATH', 'HOME', 'USER', 'LOGNAME', 'TMPDIR', 'LANG', 'LC_ALL')
    return {**{key: values[key] for key in common if key in values},
            'GOCACHE': '/tmp/cax-go-cache', 'GOWORK': 'off', 'FORCE_COLOR': '0',
            'PYTHONDONTWRITEBYTECODE': '1'}

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--external', action='store_true', help='run separate reference adapter and conformance executables')
    parser.add_argument('--test', action='store_true', help='run focused kit and command tests with the owned database')
    parser.add_argument('--test-all', action='store_true', help='run all Go tests with race and coverage, including kit matrix')
    parser.add_argument('--report', type=Path, help='sanitized output file outside private root')
    args = parser.parse_args()
    for tool in ('initdb', 'postgres', 'pg_ctl', 'pg_isready', 'go'):
        if not shutil.which(tool):
            parser.error('Required executable unavailable: ' + tool)
    env = child_env(os.environ)
    # This wrapper owns its process environment. Even read-only supervisor
    # probes inherit only common inputs, never unrelated provider credentials.
    os.environ.clear()
    os.environ.update(env)
    cancellation = supervisor.Cancellation()
    signal.signal(signal.SIGTERM, cancellation.signal)
    signal.signal(signal.SIGINT, cancellation.signal)
    root = Path(tempfile.mkdtemp(prefix='cax-conformance-', dir=supervisor.short_temp_parent()))
    original = (root.stat().st_dev, root.stat().st_ino, root.stat().st_uid)
    children = supervisor.Children(root, grace=10)
    code = 1
    clean = False
    try:
        # Existing T12 bounded helpers reserve leaders until all group signals finish.
        setup = object.__new__(supervisor.Stack)
        setup.group, setup.cancellation = children, cancellation
        setup.run_setup('initdb', ['initdb', '-D', str(root / 'postgres'), '--no-locale', '-E', 'UTF8', '--auth=trust'], env)
        with socket.socket() as reservation:
            reservation.bind(('127.0.0.1', 0))
            port = reservation.getsockname()[1]
        children.start('postgres', ['postgres', '-D', str(root / 'postgres'), '-h', '127.0.0.1', '-p', str(port), '-k', str(root), '-F'], env)
        deadline = time.monotonic() + 15
        while subprocess.run(['pg_isready', '-h', '127.0.0.1', '-p', str(port)], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=5, env=env).returncode:
            cancellation.check()
            if time.monotonic() >= deadline:
                raise RuntimeError('Owned database readiness timed out')
            time.sleep(.1)
        cancellation.starting = False
        cancellation.check()
        env.update(CAX_TEST_DATABASE_URL=f'postgres://{getpass.getuser()}@127.0.0.1:{port}/postgres?sslmode=disable', CAX_CONFORMANCE_DATABASE_URL=f'postgres://{getpass.getuser()}@127.0.0.1:{port}/postgres?sslmode=disable', CAX_CONFORMANCE_PGDATA=str(root / 'postgres'), CAX_CONFORMANCE_SYNTHETIC='1')
        if args.external:
            (root / 'bin').mkdir()
            for name, package in [('reference', './examples/agency-adapter'), ('conformance', './cmd/conformance')]:
                setup.run_setup('build-' + name, ['go', 'build', '-o', str(root / 'bin' / name), package], env)
            children.start('reference', [str(root / 'bin/reference'), '-root', str(root / 'external')], env)
            config = root / 'external/reference/config.json'
            deadline = time.monotonic() + 15
            while not config.exists():
                cancellation.check()
                if children.children['reference'].poll() is not None or time.monotonic() >= deadline:
                    raise RuntimeError('Owned reference readiness failed')
                time.sleep(.1)
            command = [str(root / 'bin/conformance'), '-config', str(config)]
        elif args.test_all:
            (REPO / 'coverage').mkdir(exist_ok=True)
            command = ['go', 'test', '-count=1', '-race', '-coverprofile=coverage/go.out', './...']
        elif args.test:
            (REPO / 'coverage').mkdir(exist_ok=True)
            command = ['go', 'test', '-race', '-coverprofile=coverage/kit.out', '-v', './tests/conformance', './cmd/conformance', './examples/agency-adapter']
        else:
            command = ['go', 'run', './cmd/conformance', '-matrix', str(root / 'matrix')]
        child = children.start('kit', command, env, process_group=True)
        code = supervisor.wait_setup_exit(child, 900)
        if code:
            children.stop('kit', terminate_group=True)
        else:
            child.wait(timeout=10)
        output = (root / 'kit.log').read_text()
        print(output, end='')
        if args.report:
            args.report.write_text(output)
    finally:
        children.close()
        info = root.lstat()
        if root.is_symlink() or (info.st_dev, info.st_ino, info.st_uid) != original or info.st_mode & 0o777 != 0o700:
            raise RuntimeError('Owned root identity changed; retained')
        if (root / 'postgres/postmaster.pid').exists():
            raise RuntimeError('Owned PostgreSQL shutdown unresolved; retained')
        if (root / 'postgres').exists():
            status = subprocess.run(['pg_ctl', '-D', str(root / 'postgres'), 'status'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=5, env=child_env(os.environ))
            if status.returncode != 3:
                raise RuntimeError('Owned PostgreSQL stop not verified; retained')
        clean = all(child.returncode is not None for child in children.children.values())
        if not clean:
            raise RuntimeError('Owned child reap unresolved; retained')
        shutil.rmtree(root)
        print('Owned synthetic processes stopped and verified; private keys/data removed.')
    return code

if __name__ == '__main__':
    raise SystemExit(main())
