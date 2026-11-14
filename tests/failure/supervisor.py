#!/usr/bin/env python3
"""Owned, local-synthetic-only fault supervisor. No discovered PID is signalled."""
import argparse
import datetime
import http.client
import json
import os
from pathlib import Path
import shlex
import signal
import socket
import socketserver
import subprocess
import time
from urllib.parse import urlsplit

REPO = Path(__file__).resolve().parents[2]
SETUP_TIMEOUT = 60


def short_temp_parent(preferred=Path('/private/tmp'), fallback=Path('/tmp')):
    """Choose a short, existing canonical parent for owned temporary roots.

    PostgreSQL and control sockets need short paths. Ignore long TMPDIR values;
    mkdtemp still creates a private 0700 directory inside this shared parent.
    """
    for candidate in (preferred, fallback):
        if candidate.is_dir():
            return candidate.resolve(strict=True)
    raise RuntimeError('No short temporary parent available')

class CleanupError(RuntimeError):
    def __init__(self, failures):
        self.failures = failures
        super().__init__('Owned cleanup unresolved: ' + ', '.join(failures))

class StartupCancelled(Exception):
    pass

class Cancellation:
    def __init__(self):
        self.requested = False
        self.starting = True

    def signal(self, *_):
        self.requested = True
        if not self.starting:
            raise KeyboardInterrupt

    def check(self):
        if self.requested:
            raise StartupCancelled('Owned startup cancelled')

def identity(pid):
    return subprocess.check_output(['ps', '-p', str(pid), '-o', 'lstart='], text=True, timeout=2).strip()

def require_waitid():
    if not callable(getattr(os, 'waitid', None)) or any(not hasattr(os, name) for name in ('WNOWAIT', 'WEXITED', 'WNOHANG', 'P_PID', 'CLD_EXITED')):
        raise RuntimeError('Safe owned setup supervision requires POSIX waitid/WNOWAIT')

def peek_exit(child):
    # Unlike Popen.poll/wait, WNOWAIT leaves the original PID reserved. No group
    # signal is permitted after that leader is reaped and its ID can be reused.
    result = os.waitid(os.P_PID, child.pid, os.WEXITED | os.WNOHANG | os.WNOWAIT)
    if result is None:
        return None
    return result.si_status if result.si_code == os.CLD_EXITED else -result.si_status

def wait_setup_exit(child, timeout):
    deadline = time.monotonic()+timeout
    while True:
        code = peek_exit(child)
        if code is not None:
            return code
        if time.monotonic() >= deadline:
            raise subprocess.TimeoutExpired(child.args, timeout)
        time.sleep(.025)

def group_states(pgid):
    # Read-only observation of this already-owned group, never PID discovery
    # for signalling. macOS killpg returns EPERM for a zombie-only group.
    output = subprocess.check_output(['ps', '-axo', 'pgid=,stat='], text=True, timeout=2)
    states = []
    for line in output.splitlines():
        fields = line.split()
        if not fields:
            continue
        if int(fields[0]) != pgid:
            continue
        if len(fields) != 2 or fields[1][0] not in 'IRSTUDtWZ':
            raise RuntimeError('Owned group process state unresolved')
        states.append(fields[1])
    return states

class Children:
    def __init__(self, root, grace=5):
        self.root, self.grace, self.children, self.starts, self.files = root, grace, {}, {}, []
        self.groups, self.group_cleanup, self.cleanup_errors = set(), set(), {}

    def start(self, name, command, env, stdout=None, process_group=False):
        if process_group:
            require_waitid()  # Fail before allocating a helper on unsupported hosts.
        if name in self.children and self.unresolved(name):
            raise ValueError('Owned child already running')
        if stdout is None:
            stdout = open(self.root / (name + '.log'), 'a')
            self.files.append(stdout)
        identity(os.getpid())  # Fail before spawning if process inspection is unavailable.
        child = subprocess.Popen(command, env=env, cwd=REPO, stdin=subprocess.PIPE,
                                 stdout=stdout, stderr=subprocess.STDOUT, text=True,
                                 start_new_session=process_group)
        self.children[name] = child
        # The group is allocated by this Popen, never found by a PID search.
        if process_group:
            self.groups.add(name)
        try:
            self.starts[name] = identity(child.pid)
        except subprocess.CalledProcessError:
            if process_group or child.poll() is None:
                raise
            self.starts[name] = None  # Already reaped; no PID signal is needed.
        return child

    def unresolved(self, name):
        child = self.children[name]
        if name in self.groups:
            return child.returncode is None or name in self.group_cleanup
        return child.poll() is None

    def stop(self, name, terminate_group=False):
        if name not in self.children:
            raise ValueError('Unknown owned child')
        child = self.children[name]
        grouped = name in self.groups
        if grouped and child.returncode is None:
            peek_exit(child)  # Assert that this leader is still our unreaped child.
            if identity(child.pid) != self.starts[name]:
                raise RuntimeError('Owned process identity changed; refusing signal')
            self.group_cleanup.add(name)
            # Finish ALL signalling while the leader PID is still reserved.
            # Failed/timed-out setup helpers are killed as one owned group.
            if any(not state.startswith('Z') for state in group_states(child.pid)):
                try:
                    os.killpg(child.pid, signal.SIGKILL)
                except ProcessLookupError:
                    pass
                except PermissionError:
                    # The last live descendant may exit between observation
                    # and signal. Never ignore EPERM while a live member remains.
                    if any(not state.startswith('Z') for state in group_states(child.pid)):
                        raise
            child.wait(timeout=self.grace)
        elif not grouped and child.poll() is None:
            if identity(child.pid) != self.starts[name]:
                raise RuntimeError('Owned process identity changed; refusing signal')
            child.terminate()
            try:
                child.wait(timeout=self.grace)
            except subprocess.TimeoutExpired:
                if identity(child.pid) != self.starts[name]:
                    raise RuntimeError('Owned process identity changed; refusing signal')
                child.kill()
                child.wait(timeout=self.grace)
        if grouped and (terminate_group or name in self.group_cleanup):
            self.group_cleanup.add(name)
            # After reaping: observations ONLY. A reused numeric PGID may cause
            # false unresolved status, but must never receive another signal.
            deadline = time.monotonic()+self.grace
            while True:
                if not group_states(child.pid):
                    self.group_cleanup.discard(name)
                    break
                if time.monotonic() >= deadline:
                    raise RuntimeError('Owned setup descendants remain unresolved')
                time.sleep(.05)
        for stream in (child.stdin, child.stdout if hasattr(child.stdout, 'close') else None):
            if stream:
                stream.close()

    def snapshot(self, check_cancel=lambda: None):
        rows = []
        for name, child in self.children.items():
            check_cancel()
            if self.unresolved(name):
                if identity(child.pid) != self.starts[name]:
                    raise RuntimeError('Owned process identity changed')
                raw = subprocess.check_output(['ps', '-p', str(child.pid), '-o', 'time=', '-o', 'rss='], text=True, timeout=2).split()
                seconds = 0
                for part in raw[0].split(':'):
                    seconds = seconds * 60 + float(part)
                rows.append(dict(name=name, pid=child.pid, start=self.starts[name], cpu_seconds=seconds, rss_kib=int(raw[1])))
        return rows

    def close(self):
        failures = {}
        for name in reversed(list(self.children)):
            try:
                self.stop(name)
            except Exception as error:
                failures[name] = type(error).__name__
        for index, file in enumerate(self.files):
            try:
                file.close()
            except Exception as error:
                failures['log:'+str(index)] = type(error).__name__
        self.cleanup_errors = failures
        if failures:
            raise CleanupError(failures)

def load_env(root):
    values = {'PATH': os.environ['PATH']}
    for filename in ('local.env', 'database.env'):
        for line in (root / filename).read_text().splitlines():
            parts = shlex.split(line)
            if parts:
                key, value = parts[-1].split('=', 1)
                values[key] = value
    return values

def ready(url, check_cancel=lambda: None):
    endpoint = urlsplit(url)
    host = endpoint.hostname or ''
    if endpoint.scheme != 'http' or not (host == '127.0.0.1' or host.endswith('.localhost')):
        raise ValueError('Owned health check requires an HTTP loopback origin')
    for _ in range(100):
        check_cancel()
        # Local services bind to IPv4. Preserve the origin's Host header without
        # relying on wildcard localhost DNS, proxies, or redirect handling.
        connection = http.client.HTTPConnection('127.0.0.1', endpoint.port, timeout=.3)
        try:
            connection.request('GET', endpoint.path, headers={'Host': endpoint.netloc})
            with connection.getresponse() as response:
                if response.status == 200:
                    check_cancel()
                    return
        except (OSError, http.client.HTTPException):
            pass
        finally:
            connection.close()
        time.sleep(.1)
    raise RuntimeError('Owned service failed readiness')

def service_env(values, name):
    common = ['PATH', 'CAX_MODE', 'CAX_SYNTHETIC_PROFILE', 'CAX_KEYS_DIR', 'CAX_CONFIG_FILE', 'CAX_CONFIG_SIGNER']
    if name.startswith('agency-'):
        suffix = name[-1].upper()
        common += ['CAX_AGENCY_' + suffix + '_DSN', 'CAX_OPERATOR_TOKEN_' + suffix, 'CAX_REVIEWER_WEB_DIR', 'CAX_LOCAL_PROJECT_FILE']
    elif name == 'gateway':
        common += ['CAX_ALLOW_FIXTURE', 'IDME_CLIENT_ID', 'IDME_CLIENT_SECRET', 'IDME_SCOPE', 'LOGIN_GOV_PRIVATE_KEY_FILE', 'LOGIN_GOV_CLAIM_REPORT_DIR']
    elif name == 'fixture-idp':
        common += ['CAX_ALLOW_FIXTURE', 'IDME_CLIENT_ID', 'IDME_CLIENT_SECRET', 'LOGIN_GOV_CLIENT_ID', 'FIXTURE_CLIENT_PUBLIC_KEY_FILE', 'FIXTURE_ISSUER', 'FIXTURE_REDIRECT_URI', 'CAX_FULLSTACK_URL']
    elif name == 'cax':
        common += ['CAX_WEB_DIR', 'CAX_ALLOW_FIXTURE', 'CAX_PERFORMANCE_METRICS']
    else:
        raise ValueError('Unknown role')
    result = {key: values[key] for key in common if key in values}
    if name.startswith('agency-'):
        result['CAX_AGENCY_ID'] = name
    return result

def setup_args(root, base, profile):
    if profile not in ('synthetic', 'logingov-fixture'):
        raise ValueError('Only local synthetic profiles are supported')
    provider = 'synthetic' if profile == 'synthetic' else 'logingov'
    args = [str(root / 'bin/devsetup'), '--local-fixture', '--provider', provider,
            '--lifecycle-events', '--base-port', str(base), '--keys-dir', str(root / 'keys'),
            '--manifest-file', str(root / 'config.jws')]
    if profile == 'synthetic':
        args += ['--synthetic-profile', 'synthetic-validated-v1']
    return args

class Stack:
    def __init__(self, root, base, pgport, profile='synthetic', cancellation=None):
        self.profile = profile
        root = root.resolve()
        self.root, self.base = root, base
        root.mkdir(mode=0o700)  # Never reuse external or prior private state.
        info = root.lstat()
        self.root_identity = (info.st_dev, info.st_ino, info.st_uid)
        self.group = Children(root)
        self.db_started = False
        self.db_acquiring, self.db_owner = False, None
        self.closed = False
        self.cancellation = cancellation or Cancellation()
        env = {**os.environ, 'GOCACHE': '/tmp/cax-go-cache', 'CAX_LOCAL_DIR': str(root), 'CAX_PG_PORT': str(pgport)}
        env.pop('NO_COLOR', None)
        env['FORCE_COLOR'] = '0'
        try:
            (root / 'bin').mkdir()
            for name in ('devsetup', 'fixture-idp', 'gateway', 'cax', 'mock-agency'):
                self.run_setup('build-'+name, ['go', 'build', '-trimpath', '-o', str(root / 'bin' / name), './cmd/' + name], env)
            for ui in ('web', 'agency-web'):
                self.run_setup('build-'+ui, ['npm', '--prefix', ui, 'run', 'build'], {**env, 'CAX_BUILD_OUT_DIR': str(root / 'assets' / ui)}, timeout=120)
            self.run_setup('metadata', setup_args(root, base, profile), env)
            # The helper can fail after pg_ctl starts the daemon. Acquisition
            # intent, not helper success, determines whether cleanup must probe.
            self.db_acquiring = True
            self.run_setup('database', ['python3', 'scripts/dev-db.py'], env)
            self.db_started = True
            self.check_database_owner()
            self.cancellation.check()
            self.env = load_env(root)
            self.cancellation.check()
            self.env.update(CAX_WEB_DIR=str(root / 'assets/web'), CAX_REVIEWER_WEB_DIR=str(root / 'assets/agency-web'))
            for name in ('fixture-idp', 'gateway', 'agency-a', 'agency-b', 'agency-c', 'agency-d', 'cax'):
                self.start(name)
            processes = self.group.snapshot(self.cancellation.check)
            self.cancellation.check()
            (root / 'ready.json').write_text(json.dumps(dict(root=str(root), base=base, provider=profile, processes=processes)))
            self.cancellation.check()
        except BaseException:
            self.close()
            raise

    def run_setup(self, name, command, env, timeout=SETUP_TIMEOUT):
        self.cancellation.check()
        name = 'setup-'+name
        child = self.group.start(name, command, env, process_group=True)
        try:
            code = wait_setup_exit(child, timeout)
        except BaseException:
            self.group.stop(name, terminate_group=True)
            raise
        if code:
            self.group.stop(name, terminate_group=True)
            raise RuntimeError('Owned setup operation failed: '+name)
        child.wait(timeout=self.group.grace)  # Success needs no group signal.
        self.cancellation.check()

    def check_database_root(self):
        info = self.root.lstat()
        if self.root.is_symlink() or (info.st_dev, info.st_ino, info.st_uid) != self.root_identity or info.st_mode & 0o777 != 0o700:
            raise RuntimeError('Owned database root identity changed')
        data = self.root / 'postgres'
        if data.is_symlink():
            raise RuntimeError('Owned PGDATA became a symlink')
        return data

    def check_database_owner(self):
        data = self.check_database_root()
        lines = (data / 'postmaster.pid').read_text().splitlines()
        pid = int(lines[0])
        if pid <= 0 or Path(lines[1]).resolve() != data.resolve():
            raise RuntimeError('PostgreSQL data directory identity mismatch')
        start = identity(pid)
        args = shlex.split(subprocess.check_output(['ps', '-p', str(pid), '-o', 'command='], text=True, timeout=3))
        if not args or Path(args[0]).name != 'postgres' or '-D' not in args or Path(args[args.index('-D')+1]).resolve() != data.resolve():
            raise RuntimeError('PostgreSQL process is not owned by this root')
        current = (pid, start)
        if self.db_owner is not None and self.db_owner != current:
            raise RuntimeError('PostgreSQL process start identity changed')
        self.db_owner = current

    def close_database(self):
        if not self.db_acquiring:
            return
        data = self.check_database_root()
        if not data.exists():
            return
        result = subprocess.run(['pg_ctl', '-D', str(data), 'status'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=3)
        if result.returncode == 3 and not (data / 'postmaster.pid').exists():
            return
        if result.returncode != 0:
            raise RuntimeError('Owned PostgreSQL status unresolved')
        self.check_database_owner()
        subprocess.run(['pg_ctl', '-D', str(data), '-m', 'fast', '-w', '-t', '10', 'stop'], check=True, stdout=subprocess.DEVNULL, timeout=12)
        result = subprocess.run(['pg_ctl', '-D', str(data), 'status'], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, timeout=3)
        if result.returncode != 3 or (data / 'postmaster.pid').exists():
            raise RuntimeError('Owned PostgreSQL stop unresolved')

    def start(self, name):
        self.cancellation.check()
        if name not in ('fixture-idp', 'gateway', 'agency-a', 'agency-b', 'agency-c', 'agency-d', 'cax'):
            raise ValueError('Unknown service')
        env = service_env(self.env, name)
        binary = name
        if name.startswith('agency-'):
            binary = 'mock-agency'
            env['CAX_AGENCY_ID'] = name
        self.group.start(name, [str(self.root / 'bin' / binary)], env)
        self.cancellation.check()
        if name == 'fixture-idp':
            url = self.env['FIXTURE_ISSUER'] + '/healthz'
        elif name.startswith('agency-'):
            url = self.env['CAX_AGENCY_' + name[-1].upper() + '_PUBLIC_URL'] + '/healthz'
        elif name == 'cax':
            url = self.env['CAX_FULLSTACK_URL'] + '/healthz'
        else:
            url = 'http://gateway.localhost:' + str(self.base+1) + '/healthz'
        ready(url, self.cancellation.check)

    def sql(self, query, suffix='A'):
        from urllib.parse import urlparse
        dsn = urlparse(self.env['CAX_AGENCY_' + suffix + '_DSN'])
        env = dict(PATH=os.environ['PATH'], PGHOST=dsn.hostname, PGPORT=str(dsn.port), PGUSER=dsn.username, PGPASSWORD=dsn.password, PGDATABASE=dsn.path[1:])
        return subprocess.check_output(['psql', '-X', '-A', '-t', '-v', 'ON_ERROR_STOP=1', '-c', query], env=env, text=True).strip()

    def aggregates(self):
        result = {}
        for suffix in 'ABCD':
            result[suffix] = json.loads(self.sql("SELECT json_build_object('pending',(SELECT count(*) FROM event_outbox),'oldest_age_seconds',(SELECT COALESCE(EXTRACT(EPOCH FROM clock_timestamp()-min(occurred_at)),0) FROM event_outbox),'decisions',(SELECT count(*) FROM decisions),'audit',(SELECT count(*) FROM audit))", suffix))
        return result

    def command(self, data):
        action, name = data['action'], data.get('service')
        if action == 'snapshot':
            return dict(at=datetime.datetime.now(datetime.timezone.utc).isoformat(), processes=self.group.snapshot(), agencies=self.aggregates())
        if action == 'drop-one-event':
            if self.profile not in ('synthetic', 'logingov-fixture') or self.env.get('CAX_ALLOW_FIXTURE') != 'true' or self.group.children.get('delivery-lock') is None or self.group.children['delivery-lock'].poll() is not None:
                raise ValueError('Explicit owned synthetic delivery hold required')
            # This is a DROP fault, never an ACK or recovery operation. Exactly one
            # owned queued grant event, captured and removed within one transaction.
            count = self.sql("WITH victim AS (SELECT id FROM event_outbox WHERE event_type='grant-changed' ORDER BY occurred_at DESC,id LIMIT 1 FOR UPDATE), dropped AS (DELETE FROM event_outbox WHERE id IN (SELECT id FROM victim) RETURNING id) SELECT count(*) FROM dropped")
            if count != '1':
                raise ValueError('Expected one synthetic event to drop')
            return {'explicitly_dropped': 1}
        if action == 'hold-delivery':
            # Agency API restarts against retained DB; only delivery leadership waits.
            self.group.stop('agency-a')
            from urllib.parse import urlparse
            dsn = urlparse(self.env['CAX_AGENCY_A_DSN'])
            env = dict(PATH=os.environ['PATH'], PGHOST=dsn.hostname, PGPORT=str(dsn.port), PGUSER=dsn.username, PGPASSWORD=dsn.password, PGDATABASE=dsn.path[1:])
            child = self.group.start('delivery-lock', ['psql', '-X', '-q', '-A', '-t', '-v', 'ON_ERROR_STOP=1'], env, stdout=subprocess.PIPE)
            child.stdin.write("SELECT 'ready' FROM (SELECT pg_advisory_lock(1790634829)) locked;\n")
            child.stdin.flush()
            # Bounded readiness: the worker has stopped and released its lock.
            import select
            deadline = time.monotonic()+5
            while time.monotonic()<deadline:
                if select.select([child.stdout], [], [], .1)[0] and child.stdout.readline().strip() == 'ready':
                    break
            else:
                raise RuntimeError('Delivery lock not acquired')
            self.start('agency-a')
        elif action == 'release-delivery':
            self.group.stop('delivery-lock')
        elif action == 'stop':
            self.group.stop(name)
        elif action == 'start':
            self.start(name)
        else:
            raise ValueError('Unknown action')
        return {'ok': True}

    def close(self):
        if self.closed:
            return
        failures = {}
        try:
            self.group.close()
        except CleanupError as error:
            failures.update({'child:'+name: kind for name, kind in error.failures.items()})
        except Exception as error:
            failures['children'] = type(error).__name__
        database_stopped = False
        try:
            if any(name.startswith('setup-') and self.group.unresolved(name)
                   for name in self.group.children):
                raise RuntimeError('Database acquisition helper remains unresolved')
            self.close_database()
            database_stopped = True
        except Exception as error:
            failures['postgres'] = type(error).__name__
        children_stopped = not any(self.group.unresolved(name) for name in self.group.children)
        complete = children_stopped and database_stopped and not failures
        (self.root / 'stopped.json').write_text(json.dumps({'all_owned_children_reaped': children_stopped, 'postgres_stopped': database_stopped, 'cleanup_complete': complete, 'unresolved': failures}))
        self.closed = complete
        if not complete:
            raise CleanupError(failures)

def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--root', required=True, type=Path)
    parser.add_argument('--base', type=int, default=39080)
    parser.add_argument('--pgport', type=int, default=59433)
    parser.add_argument('--profile', choices=['synthetic', 'logingov-fixture'], default='synthetic')
    parser.add_argument('--action')
    parser.add_argument('--service')
    args = parser.parse_args()
    if args.action:
        with socket.socket(socket.AF_UNIX) as client:
            client.settimeout(30)
            client.connect(str(args.root / 'control.sock'))
            client.sendall(json.dumps({'action':args.action, 'service':args.service}).encode()+b'\n')
            response = json.loads(client.makefile().readline())
            if 'error' in response:
                raise SystemExit(response['error'])
            print(json.dumps(response))
        return
    os.umask(0o077)
    cancellation = Cancellation()
    signal.signal(signal.SIGTERM, cancellation.signal)
    signal.signal(signal.SIGINT, cancellation.signal)
    # Signals during construction only request cancellation. Every setup helper
    # has a finite timeout and is settled before construction can probe PGDATA.
    try:
        stack = Stack(args.root, args.base, args.pgport, args.profile, cancellation)
    except StartupCancelled:
        return
    class Handler(socketserver.StreamRequestHandler):
        def handle(self):
            try:
                result = stack.command(json.loads(self.rfile.readline(4096)))
            except Exception as error:
                result = {'error': type(error).__name__ + ': owned operation failed'}
            self.wfile.write(json.dumps(result).encode()+b'\n')
    try:
        cancellation.starting = False
        cancellation.check()
        with socketserver.UnixStreamServer(str(args.root / 'control.sock'), Handler) as server:
            server.serve_forever(poll_interval=.2)
    except (KeyboardInterrupt, StartupCancelled):
        pass
    finally:
        # A repeated signal cannot abort independent cleanup midway through it.
        cancellation.starting = True
        stack.close()

if __name__ == '__main__':
    main()
