#!/usr/bin/env python3
"""Exercise an owned CAX sandbox or fixture with one Login.gov identity."""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import signal
import subprocess
import threading
import time

repo = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('native_local', repo / 'scripts/native-local.py')
native = importlib.util.module_from_spec(spec)
spec.loader.exec_module(native)

CASES = {'boundaries': 'citizen subscription and agency boundaries',
         'late-event': 'old agency event leaves the new session intact',
         **{f'history-{outcome}': f'private dashboard history after {outcome}'
            for outcome in ('cancel', 'error', 'idle')}}


def relay(child, root):
    with (root / 'boundary-playwright.log').open('x') as log:
        for line in child.stdout:
            log.write(line)
            log.flush()
            for word in line.split():
                if word.startswith('CAX_') and word.isupper() and word.replace('_', '').isalnum():
                    print(word, flush=True)


def run_browser(stack, args):
    root = stack.root
    owned_agency = stack.group.children['agency-a']
    controls = root / 'browser-control'
    result = root / 'browser-control-result'
    if controls.exists() or result.exists() or (root / 'boundary-playwright.log').exists():
        raise RuntimeError('Choose fresh owned test state.')
    env = {key: os.environ[key] for key in ('PATH', 'HOME', 'TMPDIR', 'PLAYWRIGHT_CHANNEL') if key in os.environ}
    if args.case == 'late-event':
        subprocess.run(['go', 'build', '-o', str(root / 'send-lifecycle-probe'),
                        './tests/failure/testdata/send-lifecycle-probe.go'],
                       env={**env, 'GOCACHE': '/tmp/cax-go-cache'}, check=True, timeout=120)
    env.update(CAX_FULLSTACK_URL=f'http://cax.localhost:{args.base}', CAX_LIVE_BOUNDARY_ROOT=str(root),
               CAX_LIVE_BOUNDARY_MODE=args.mode, CAX_LIVE_BOUNDARY_EXPIRY='1' if args.expiry else '0')
    env.update({f'CAX_AGENCY_{agency}_DSN': stack.env[f'CAX_AGENCY_{agency}_DSN'] for agency in 'AB'})
    flags = [str(repo / 'web/node_modules/.bin/playwright'), 'test', '--config',
             'web/playwright.logingov-sandbox.config.ts', '--output', str(root / 'boundary-browser-results'),
             '--grep', CASES[args.case]]
    if args.mode == 'real':
        flags.append('--headed')
    child = subprocess.Popen(flags, env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
    reader = threading.Thread(target=relay, args=(child, root))
    reader.start()
    paused = None
    try:
        while child.poll() is None:
            stack.cancellation.check()
            if owned_agency.poll() is not None:
                raise RuntimeError('The owned retirement agency exited.')
            if controls.is_file():
                action = controls.read_text()
                controls.unlink()
                if action == 'pause' and paused is None:
                    owned_agency.send_signal(signal.SIGSTOP)
                    paused = time.monotonic()
                elif action == 'resume' and paused is not None:
                    owned_agency.send_signal(signal.SIGCONT)
                    paused = None
                else:
                    raise RuntimeError('Unexpected owned agency control.')
                result.write_text(action)
            if paused is not None and time.monotonic() - paused > 30:
                raise RuntimeError('The retirement agency pause exceeded its limit.')
            time.sleep(.05)
    finally:
        if paused is not None and owned_agency.poll() is None:
            owned_agency.send_signal(signal.SIGCONT)
        if child.poll() is None:
            child.terminate()
            child.wait(timeout=12)
        reader.join(timeout=5)
    return child.returncode


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root', required=True)
    parser.add_argument('--base', type=int, required=True)
    parser.add_argument('--pgport', type=int, required=True)
    parser.add_argument('--mode', choices=('real', 'fixture'), required=True)
    parser.add_argument('--case', choices=CASES, default='boundaries')
    parser.add_argument('--expiry', action='store_true', help='Use a second sign-in with the same account to observe wall-clock expiry.')
    args = parser.parse_args()
    if args.expiry and args.case != 'boundaries':
        parser.error('--expiry is only available for the boundaries case.')
    os.umask(0o077)
    root = Path(args.root)
    if (root / 'postgres').exists():
        raise ValueError('Use isolated test state with a fresh agency database.')
    if args.mode == 'real' and not (root / 'config.jws').is_file():
        raise ValueError('An isolated signed registered Login.gov configuration is required.')
    if args.mode == 'fixture' and root.exists() and any(root.iterdir()):
        raise ValueError('Start fixtures from empty owned state.')
    cancel = native.Cancellation()
    for sig in (signal.SIGTERM, signal.SIGINT):
        signal.signal(sig, cancel.signal)
    stack = native.NativeStack(root, args.base, args.pgport, 'logingov', '', cancel, 'logingov-boundaries', args.mode == 'real')
    try:
        expected = 'actual-provider' if args.mode == 'real' else 'fixture'
        if stack.profile != expected:
            raise ValueError('The signed profile does not match the requested test mode.')
        cancel.starting = False
        return run_browser(stack, args)
    finally:
        cancel.starting = True
        stack.close()


if __name__ == '__main__':
    raise SystemExit(main())
