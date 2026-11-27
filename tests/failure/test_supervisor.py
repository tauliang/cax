import importlib.util
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from contextlib import contextmanager

spec = importlib.util.spec_from_file_location('supervisor', Path(__file__).with_name('supervisor.py'))
m = importlib.util.module_from_spec(spec)
spec.loader.exec_module(m)

class OwnershipTests(unittest.TestCase):
    def test_health_check_dials_ipv4_loopback_and_keeps_host(self):
        import http.server
        import socket
        import threading
        from unittest.mock import patch

        requests = []

        class Handler(http.server.BaseHTTPRequestHandler):
            def do_GET(self):
                requests.append((self.path, self.headers['Host']))
                self.send_response(200)
                self.end_headers()

            def log_message(self, *_):
                pass

        real_create_connection = socket.create_connection

        def connect(address, *args, **kwargs):
            if address[0] != '127.0.0.1':
                raise OSError('this host only resolves IPv4 loopback')
            return real_create_connection(address, *args, **kwargs)

        with http.server.HTTPServer(('127.0.0.1', 0), Handler) as server:
            origin = f'gateway.localhost:{server.server_port}'
            worker = threading.Thread(target=server.serve_forever)
            worker.start()
            try:
                with patch.object(socket, 'create_connection', side_effect=connect), patch.object(m.time, 'sleep'):
                    m.ready(f'http://{origin}/healthz')
                self.assertEqual(requests, [('/healthz', origin)])
            finally:
                server.shutdown()
                worker.join()

    def test_targeted_restart_preserves_sibling_and_refuses_foreign_pid(self):
        with tempfile.TemporaryDirectory() as tmp:
            group = m.Children(Path(tmp))
            command = [sys.executable, '-c', 'import time; time.sleep(60)']
            try:
                a = group.start('a', command, {})
                b = group.start('b', command, {})
                group.stop('a')
                self.assertIsNotNone(a.poll())
                self.assertIsNone(b.poll())
                newer = group.start('a', command, {})
                self.assertNotEqual(a.pid, newer.pid)
                with self.assertRaises(ValueError):
                    group.stop(str(b.pid))
                self.assertIsNone(b.poll())
                self.assertEqual(len(group.snapshot()), 2)
            finally:
                group.close()
            self.assertIsNotNone(b.poll())
            self.assertIsNotNone(newer.poll())

    def test_existing_state_is_never_reused_or_overwritten(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            sentinel = root / 'private-existing-state'
            sentinel.write_text('keep')
            with self.assertRaises(FileExistsError):
                m.Stack(root, 39080, 59433)
            self.assertEqual(sentinel.read_text(), 'keep')

    def test_changed_identity_is_not_signalled(self):
        with tempfile.TemporaryDirectory() as tmp:
            group = m.Children(Path(tmp))
            child = group.start('owned', [sys.executable, '-c', 'import time;time.sleep(60)'], {})
            start = group.starts['owned']
            try:
                group.starts['owned'] = 'different process'
                with self.assertRaises(RuntimeError):
                    group.stop('owned')
                self.assertIsNone(child.poll())
            finally:
                group.starts['owned'] = start
                group.close()

    def test_setup_accepts_only_local_fixture_profiles(self):
        root = Path('/private/tmp/owned')
        args = m.setup_args(root, 39080, 'logingov-fixture')
        self.assertIn('--local-fixture', args)
        self.assertEqual(args[args.index('--provider')+1], 'logingov')
        with self.assertRaises(ValueError):
            m.setup_args(root, 39080, 'real-logingov')
        with self.assertRaises(ValueError):
            m.setup_args(root, 39080, 'idme')

    def test_role_environments_do_not_distribute_other_service_credentials(self):
        values = dict(PATH='/bin', CAX_MODE='local', CAX_KEYS_DIR='/owned/keys',
                      CAX_AGENCY_A_DSN='a-private', CAX_AGENCY_B_DSN='b-private',
                      CAX_OPERATOR_TOKEN_A='operator-a', CAX_OPERATOR_TOKEN_B='operator-b',
                      LOGIN_GOV_PRIVATE_KEY_FILE='gateway-only', IDME_CLIENT_SECRET='fixture-only',
                      CAX_WEB_DIR='citizen', CAX_REVIEWER_WEB_DIR='reviewer', CAX_ALLOW_FIXTURE='true', CAX_PERFORMANCE_METRICS='true')
        agency = m.service_env(values, 'agency-a')
        self.assertEqual(agency['CAX_AGENCY_A_DSN'], 'a-private')
        self.assertNotIn('CAX_AGENCY_B_DSN', agency)
        self.assertNotIn('CAX_OPERATOR_TOKEN_B', agency)
        self.assertNotIn('LOGIN_GOV_PRIVATE_KEY_FILE', agency)
        self.assertNotIn('IDME_CLIENT_SECRET', agency)
        gateway = m.service_env(values, 'gateway')
        self.assertEqual(gateway['LOGIN_GOV_PRIVATE_KEY_FILE'], 'gateway-only')
        self.assertNotIn('CAX_AGENCY_A_DSN', gateway)
        self.assertNotIn('LOGIN_GOV_PRIVATE_KEY_FILE', m.service_env(values, 'cax'))
        self.assertEqual(m.service_env(values, 'cax')['CAX_PERFORMANCE_METRICS'], 'true')
        for role in ('gateway', 'fixture-idp', 'agency-a'):
            self.assertNotIn('CAX_PERFORMANCE_METRICS', m.service_env(values, role))
        self.assertNotIn('LOGIN_GOV_PRIVATE_KEY_FILE', m.service_env(values, 'fixture-idp'))

    def test_bounded_cleanup_escalates_only_owned_child(self):
        with tempfile.TemporaryDirectory() as tmp:
            group = m.Children(Path(tmp), grace=.1)
            try:
                child = group.start('stubborn', [sys.executable, '-c', 'import signal,time; signal.signal(signal.SIGTERM,signal.SIG_IGN); print("ready",flush=True); time.sleep(60)'], {}, stdout=subprocess.PIPE)
                self.assertEqual(child.stdout.readline().strip(), 'ready')
                group.stop('stubborn')
                self.assertIsNotNone(child.poll())
            finally:
                group.close()

    def test_setup_group_signals_before_reaping_and_preserves_unrelated_sibling(self):
        import os
        from unittest.mock import patch
        with tempfile.TemporaryDirectory() as tmp:
            group = m.Children(Path(tmp), grace=.2)
            command = [sys.executable, '-c', 'import time;time.sleep(60)']
            helper = group.start('helper', command, {}, process_group=True)
            sibling = group.start('sibling', command, {})
            real_killpg = os.killpg
            def guarded_signal(pgid, sig):
                if pgid == helper.pid and sig != 0:
                    self.assertIsNone(helper.returncode,
                                      'group signal after leader reaping can hit a reused PGID')
                return real_killpg(pgid, sig)
            try:
                with patch.object(m.os, 'killpg', side_effect=guarded_signal):
                    group.stop('helper')
                self.assertIsNotNone(helper.returncode)
                self.assertIsNone(sibling.poll())
            finally:
                # The RED guard blocks the unsafe second signal. This fixture
                # has no descendants: observe absence before discarding its flag.
                if helper.returncode is not None:
                    try:
                        real_killpg(helper.pid, 0)
                    except ProcessLookupError:
                        group.group_cleanup.discard('helper')
                group.close()

    def test_unsupported_waitid_rejects_before_allocating_helper(self):
        from unittest.mock import patch
        with tempfile.TemporaryDirectory() as tmp:
            group = m.Children(Path(tmp))
            try:
                with patch.object(m.os, 'waitid', None):
                    with self.assertRaisesRegex(RuntimeError, 'WNOWAIT'):
                        group.start('helper', [sys.executable, '-c', 'import time;time.sleep(60)'], {}, process_group=True)
                self.assertEqual(group.children, {})
                self.assertFalse((Path(tmp)/'helper.log').exists())
            finally:
                group.close()

    def test_group_observation_rejects_unknown_state_and_inspection_error(self):
        from unittest.mock import patch
        with patch.object(m.subprocess, 'check_output', return_value='123 ?\n'):
            with self.assertRaises(RuntimeError):
                m.group_states(123)
        with patch.object(m.subprocess, 'check_output', side_effect=subprocess.CalledProcessError(1, 'ps')):
            with self.assertRaises(subprocess.CalledProcessError):
                m.group_states(123)

# Lifecycle regressions use real freshly initialized PostgreSQL and signed local
# metadata. The injected failure preserves the helper's actual startup effects.
class StartupLifecycleTests(unittest.TestCase):
    @contextmanager
    def owned_root(self, prefix):
        import shutil
        # Short private paths also stay within PostgreSQL's Unix socket limit.
        parent = Path(tempfile.mkdtemp(prefix=prefix, dir=m.short_temp_parent()))
        root = parent/'stack'
        try:
            yield root
        finally:
            if (root/'postgres').exists():
                if self.pg_status(root) != 3 or (root/'postgres/postmaster.pid').exists():
                    raise RuntimeError('Unresolved owned test state retained: '+str(root))
            shutil.rmtree(parent)

    def pg_status(self, root):
        return subprocess.run(['pg_ctl', '-D', str(root / 'postgres'), 'status'],
                              stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                              timeout=5).returncode

    def cleanup_owned(self, root, stack=None):
        if stack is not None:
            for name in list(stack.group.children):
                stack.group.stop(name)
        if self.pg_status(root) == 0:
            subprocess.run(['pg_ctl', '-D', str(root / 'postgres'), '-m', 'fast',
                            '-w', '-t', '10', 'stop'], check=True,
                           stdout=subprocess.DEVNULL, timeout=15)
        self.assertEqual(self.pg_status(root), 3)
        self.assertFalse((root / 'postgres/postmaster.pid').exists())

    def test_failure_after_real_postgres_start_stops_owned_database(self):
        from unittest.mock import patch
        real_popen = subprocess.Popen
        with self.owned_root('cax-t12-partial-') as root:
            started = False
            owner = self
            class FailAfterStart(real_popen):
                observed = False
                def __init__(self, args, **kwargs):
                    self.failing_helper = args[:2] == ['python3', 'scripts/dev-db.py']
                    if self.failing_helper:
                        args = [sys.executable, '-c', "import runpy;runpy.run_path('scripts/dev-db.py',run_name='__main__');raise SystemExit(7)"]
                    super().__init__(args, **kwargs)

                def wait(self, *args, **kwargs):
                    nonlocal started
                    result = super().wait(*args, **kwargs)
                    if self.failing_helper and not self.observed:
                        self.observed = True
                        started = owner.pg_status(root) == 0
                        owner.assertEqual(result, 7)
                    return result
            try:
                with patch.object(m.subprocess, 'Popen', FailAfterStart):
                    with self.assertRaises((RuntimeError, subprocess.CalledProcessError)):
                        m.Stack(root, 45080, 59435)
                self.assertTrue(started)
                self.assertEqual(self.pg_status(root), 3,
                                 'failed provisioning left owned PostgreSQL alive')
            finally:
                self.cleanup_owned(root)

    def test_one_child_cleanup_failure_still_stops_siblings_and_database_then_retries(self):
        with self.owned_root('cax-t12-cleanup-') as root:
            stack = m.Stack(root, 45080, 59435)
            start = stack.group.starts['agency-a']
            stack.group.starts['agency-a'] = 'unverified process identity'
            try:
                with self.assertRaises(RuntimeError):
                    stack.close()
                self.assertIsNone(stack.group.children['agency-a'].poll(),
                                  'identity refusal must not signal that process')
                for name, child in stack.group.children.items():
                    if name != 'agency-a':
                        self.assertIsNotNone(child.poll(), 'independent cleanup skipped '+name)
                self.assertEqual(self.pg_status(root), 3)
                self.assertFalse(stack.closed, 'incomplete cleanup cannot become terminal')
                stack.group.starts['agency-a'] = start
                stack.close()
                self.assertTrue(stack.closed)
                self.assertTrue(all(p.poll() is not None for p in stack.group.children.values()))
            finally:
                stack.group.starts['agency-a'] = start
                self.cleanup_owned(root, stack)

    def test_database_identity_refusal_remains_unresolved_and_retryable(self):
        import json
        with self.owned_root('cax-t12-db-identity-') as root:
            stack = m.Stack(root, 45080, 59435)
            owner = stack.db_owner
            stack.db_owner = (owner[0], 'unverified start identity')
            try:
                with self.assertRaises(RuntimeError):
                    stack.close()
                self.assertTrue(all(p.poll() is not None for p in stack.group.children.values()))
                self.assertEqual(self.pg_status(root), 0, 'unverified database must not be signalled')
                result = json.loads((root/'stopped.json').read_text())
                self.assertFalse(result['postgres_stopped'])
                self.assertFalse(result['cleanup_complete'])
                self.assertIn('postgres', result['unresolved'])
                self.assertFalse(stack.closed)
                stack.db_owner = owner
                stack.close()
                self.assertTrue(stack.closed)
            finally:
                stack.db_owner = owner
                self.cleanup_owned(root, stack)

    def test_setup_timeout_reaps_its_owned_process_group(self):
        import os
        import json
        with self.owned_root('cax-t12-setup-timeout-') as root:
            stack = m.Stack(root, 45080, 59435)
            marker = root/'descendant.json'
            child_code = 'import signal,time;signal.signal(signal.SIGTERM,signal.SIG_IGN);time.sleep(60)'
            parent_code = ('import subprocess,sys,signal,time,json,os;'
                           'signal.signal(signal.SIGTERM,signal.SIG_IGN);'
                           'p=subprocess.Popen([sys.executable,"-c",sys.argv[2]]);'
                           'open(sys.argv[1],"w").write(json.dumps({"pid":p.pid,"group":os.getpgrp()}));'
                           'time.sleep(60)')
            try:
                with self.assertRaises(subprocess.TimeoutExpired):
                    stack.run_setup('timeout-regression', [sys.executable, '-c', parent_code,
                                    str(marker), child_code], {'PATH':os.environ['PATH']}, timeout=.4)
                descendant = json.loads(marker.read_text())
                helper = stack.group.children['setup-timeout-regression']
                self.assertEqual(descendant['group'], helper.pid)
                self.assertIsNotNone(helper.poll())
                with self.assertRaises(ProcessLookupError):
                    os.killpg(helper.pid, 0)
                with self.assertRaises(subprocess.CalledProcessError):
                    m.identity(descendant['pid'])
                self.assertFalse(stack.group.group_cleanup)
                for name, process in stack.group.children.items():
                    if not name.startswith('setup-'):
                        self.assertIsNone(process.poll(), 'setup-group timeout stopped unrelated '+name)
            finally:
                stack.close()
                self.cleanup_owned(root, stack)

    def test_sigterm_during_constructor_settles_helper_and_cleans_real_database(self):
        import signal
        self.assert_startup_signal_cleanup(signal.SIGTERM)

    def test_sigint_during_constructor_settles_helper_and_cleans_real_database(self):
        import signal
        self.assert_startup_signal_cleanup(signal.SIGINT)

    def assert_startup_signal_cleanup(self, requested_signal):
        import os
        import time
        import signal
        driver = '''
import importlib.util,sys,time
from pathlib import Path
spec=importlib.util.spec_from_file_location('owned_supervisor',sys.argv[1])
m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
root=Path(sys.argv[2]);real_popen=m.subprocess.Popen
# Gate after the actual owned database is running but before construction returns.
class Gated(real_popen):
 gated=False
 def wait(self,*args,**kwargs):
  result=super().wait(*args,**kwargs)
  if self.args[:2]==['python3','scripts/dev-db.py'] and not self.gated:
   self.gated=True
   (root/'started-gate').touch()
   deadline=time.monotonic()+10
   while not(root/'release-gate').exists() and time.monotonic()<deadline:time.sleep(.01)
  return result
m.subprocess.Popen=Gated
sys.argv=['supervisor','--root',str(root),'--base','45080','--pgport','59435']
m.main()
'''
        with self.owned_root('cax-t12-signal-') as root:
            child = subprocess.Popen([sys.executable, '-c', driver,
                                      str(Path(m.__file__).resolve()), str(root)],
                                     env={**os.environ, 'GOCACHE':'/tmp/cax-go-cache'},
                                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
            try:
                deadline = time.monotonic()+40
                while not(root/'started-gate').exists() and time.monotonic()<deadline:
                    self.assertIsNone(child.poll(), 'constructor exited before startup gate')
                    time.sleep(.05)
                self.assertTrue((root/'started-gate').exists())
                self.assertEqual(self.pg_status(root), 0)
                child.send_signal(requested_signal)
                # Cancellation must wait for the active helper boundary, not abandon it.
                time.sleep(.1)
                (root/'release-gate').touch()
                child.wait(timeout=20)
                self.assertEqual(self.pg_status(root), 3,
                                 'SIGTERM during construction leaked owned PostgreSQL')
                self.assertEqual(child.returncode, 0)
                import json
                self.assertTrue(json.loads((root/'stopped.json').read_text())['all_owned_children_reaped'])
            finally:
                if child.poll() is None:
                    (root/'release-gate').touch()
                    child.terminate()
                    child.wait(timeout=20)
                self.cleanup_owned(root)

if __name__ == '__main__':
    unittest.main()
