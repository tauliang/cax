#!/usr/bin/env python3
"""Run mutation-bearing local journeys against independently owned fresh fixtures.

No existing state is reset or deleted. Each owned foreground launcher is stopped
by its parent; failure leaves its private files for diagnosis.
"""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time

REPO = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(REPO / 'tests/failure'))
from supervisor import load_env, short_temp_parent

CASES = [
 'real local stack: anonymous five-bundle discovery',
 'real local stack: public catalog and cancelled OIDC sign-in remain private',
 'real local stack: isolated people, pending request rediscovery, cancellation, approval, launches, revocation, and logout',
 'college student bundle: isolated consent, requests, approval, launch and revocation',
 'synthetic lifecycle: information response, approval and rediscovery',
 'synthetic lifecycle: denial and information cancellation block late responses',
 'all five bundle reviews edit before consent and isolate overlapping connections',
 'native retry generation survives two lost portal responses and a reload',
 'withdrawal prevents an agency response from returning through browser history',
]

def validate_counts(stats, expected):
    if stats.get('expected') != expected or any(stats.get(k) != 0 for k in ('skipped', 'unexpected', 'flaky')):
        raise RuntimeError(f'expected {expected} passing tests and no skipped, unexpected or flaky tests')


def run_browser(command, env, root, expected):
    report = root.with_name(root.name + '.playwright.json')
    env = dict(env, PLAYWRIGHT_JSON_OUTPUT_NAME=str(report), FORCE_COLOR='0')
    env.pop('NO_COLOR', None)
    completed = subprocess.run(command + ['--reporter=line,json'], cwd=REPO, env=env)
    if completed.returncode != 0 or not report.is_file():
        raise RuntimeError('browser group failed or did not produce its private report')
    validate_counts(json.loads(report.read_text())['stats'], expected)
    print(f'Validated {expected} passed, 0 skipped, 0 unexpected, 0 flaky.', flush=True)


def run_group(root, base, pgport, provider, config, title=None):
    env = dict({k: os.environ[k] for k in ('PATH', 'HOME', 'TMPDIR', 'CI', 'PLAYWRIGHT_CHANNEL') if k in os.environ}, CAX_LOCAL_DIR=str(root), CAX_LOCAL_BASE_PORT=str(base), CAX_PG_PORT=str(pgport), CAX_PROVIDER=provider, CAX_SCENARIO_PROJECT='journey', CAX_SYNTHETIC_PROFILE='synthetic-validated-v1' if provider == 'synthetic' else '')
    with root.with_name(root.name + '.launcher.log').open('x') as log:
        # The launcher reports sanitized startup stages on stderr. The fixture's
        # credentials, child output, and browser report stay in the private root.
        stack = subprocess.Popen(['bash', 'scripts/dev.sh'], cwd=REPO, env=env, stdout=log)
        try:
            deadline = time.monotonic() + 240
            while not (root / 'ready.json').is_file():
                if stack.poll() is not None: raise RuntimeError('owned fixture exited before readiness')
                if time.monotonic() >= deadline: raise RuntimeError('owned fixture readiness timed out')
                time.sleep(.2)
            env.update(load_env(root))
            env.update(CAX_FULLSTACK='1', CAX_FULLSTACK_URL=f'http://cax.localhost:{base}', CAX_TEST_PROVIDER=provider,
                       CAX_DEMOCTL=str(root / 'democtl'), CAX_TIMED_GRANTS_E2E='1', CAX_TEST_VERIFICATION='1', CAX_REVIEWER_URL=f'http://review-agency-a.localhost:{base + 20}')
            command = [str(REPO / 'web/node_modules/.bin/playwright'), 'test', '--config', str(REPO / ('web/playwright.' + config + '.config.ts'))]
            if title: command += ['--grep', re.escape(title) + '$']
            counts = {'fullstack': 1, 'reviewer': 2, 'reviewer-multitab': 3, 'timed': 1, 'synthetic': 9, 'events': 1, 'delivery': 1}
            run_browser(command, env, root, counts[config])
        finally:
            if stack.poll() is None:
                stack.terminate()
                try: stack.wait(timeout=60)
                except subprocess.TimeoutExpired: raise RuntimeError('owned fixture shutdown unresolved; state retained')
            if stack.returncode != 0:
                raise RuntimeError('owned fixture shutdown or startup failed; state retained')

def run_failure_group(root, base, pgport, profile):
    env = {k: os.environ[k] for k in ('PATH', 'HOME', 'TMPDIR', 'CI', 'PLAYWRIGHT_CHANNEL') if k in os.environ}
    with root.with_name(root.name + '.launcher.log').open('x') as log:
        stack = subprocess.Popen(['python3', 'tests/failure/supervisor.py', '--root', str(root), '--base', str(base), '--pgport', str(pgport), '--profile', profile], cwd=REPO, env=env, stdout=log, stderr=subprocess.STDOUT)
        try:
            deadline = time.monotonic() + 240
            while not (root / 'control.sock').exists():
                if stack.poll() is not None: raise RuntimeError('owned fault fixture exited before readiness')
                if time.monotonic() >= deadline: raise RuntimeError('owned fault fixture readiness timed out')
                time.sleep(.2)
            env.update(load_env(root))
            env.update(CAX_FAILURE_ROOT=str(root), CAX_FULLSTACK_URL=f'http://cax.localhost:{base}', CAX_TEST_PROVIDER='synthetic', CAX_FAILURE_PROFILE=profile)
            title = 'lost event' if profile == 'synthetic' else 'Login.gov-profile'
            run_browser([str(REPO / 'web/node_modules/.bin/playwright'), 'test', '--config', str(REPO / 'web/playwright.failure.config.ts'), '--grep', title], env, root, 1)
        finally:
            if stack.poll() is None:
                stack.terminate()
                try: stack.wait(timeout=60)
                except subprocess.TimeoutExpired: raise RuntimeError('owned fault fixture shutdown unresolved')
            if stack.returncode != 0: raise RuntimeError('owned fault fixture shutdown or startup failed')


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--base-port', type=int, default=42080)
    parser.add_argument('--pg-port', type=int, default=57432)
    parser.add_argument('--only', help='run groups whose name contains this text')
    parser.add_argument('--root', type=Path, help='fresh empty parent; default creates a private temporary parent')
    args = parser.parse_args()
    temp_base = short_temp_parent()
    parent = args.root or Path(tempfile.mkdtemp(prefix='cax-journeys-', dir=temp_base)).resolve()
    if not parent.is_dir() or parent.is_symlink() or any(parent.iterdir()) or parent.stat().st_uid != os.getuid() or parent.stat().st_mode & 0o077:
        raise SystemExit('journey parent must be an empty private directory')
    groups_run = 0
    for provider in ('idme', 'logingov'):
        for index, title in enumerate(CASES):
            if args.only and args.only not in f'{provider}:{title}': continue
            root = parent / f'{provider}-{index}'
            root.mkdir(mode=0o700)
            print(f'{provider}: {title}', flush=True)
            run_group(root, args.base_port, args.pg_port, provider, 'fullstack', title)
            groups_run += 1
    for provider, config in [('logingov', 'reviewer'), ('logingov', 'reviewer-multitab'), ('logingov', 'timed'), ('synthetic', 'synthetic'), ('synthetic', 'events'), ('synthetic', 'delivery')]:
        if args.only and args.only not in f'{provider}:{config}': continue
        root = parent / (provider + '-' + config)
        root.mkdir(mode=0o700)
        print(f'{provider}: {config}', flush=True)
        run_group(root, args.base_port, args.pg_port, provider, config)
        groups_run += 1
    for profile in ('synthetic', 'logingov-fixture'):
        if args.only and args.only not in f'failure:{profile}': continue
        root = parent / ('failure-' + profile)
        if len(os.fsencode(root / 'control.sock')) >= 100: raise SystemExit('journey parent path is too long for the fault-control socket')
        print(f'failure: {profile}', flush=True)
        run_failure_group(root, args.base_port, args.pg_port, profile)
        groups_run += 1
    if not groups_run: raise SystemExit('No journey group matched; no evidence produced')
    print('Fresh local fixture journeys completed; retained private state:', parent)

if __name__ == '__main__': main()
