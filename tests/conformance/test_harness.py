import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location('conformance_harness', Path(__file__).resolve().parents[2] / 'scripts/conformance.py')
harness = importlib.util.module_from_spec(spec)
spec.loader.exec_module(harness)

class EnvironmentBoundaryTests(unittest.TestCase):
    def test_only_explicit_common_environment_reaches_children(self):
        values = {'PATH': '/safe/bin', 'HOME': '/safe/home', 'USER': 'synthetic',
                  'LOGIN_GOV_PRIVATE_KEY_FILE': 'must-not-pass', 'IDME_CLIENT_SECRET': 'must-not-pass',
                  'CAX_OPERATOR_TOKEN_A': 'must-not-pass', 'CAX_AGENCY_A_DSN': 'must-not-pass',
                  'AWS_SECRET_ACCESS_KEY': 'must-not-pass', 'GOWORK': '/unrelated', 'NO_COLOR': '1'}
        env = harness.child_env(values)
        self.assertEqual(env['PATH'], '/safe/bin')
        self.assertEqual(env['HOME'], '/safe/home')
        self.assertEqual(env['GOWORK'], 'off')
        self.assertEqual(env['FORCE_COLOR'], '0')
        self.assertNotIn('must-not-pass', env.values())
        self.assertNotIn('NO_COLOR', env)


class PortableTemporaryRootTests(unittest.TestCase):
    def test_falls_back_when_macos_temp_is_absent_and_resolves_canonical_path(self):
        import tempfile
        helper = getattr(harness.supervisor, 'short_temp_parent', None)
        self.assertTrue(callable(helper), 'portable short temporary parent is required')
        with tempfile.TemporaryDirectory() as temp:
            parent = Path(temp).resolve()
            real = parent / 'linux-tmp'; real.mkdir()
            alias = parent / 'tmp'; alias.symlink_to(real, target_is_directory=True)
            selected = helper(parent / 'missing-private-tmp', alias)
            self.assertEqual(selected, real.resolve())
            with tempfile.TemporaryDirectory(prefix='cax-check-', dir=selected) as owned:
                path = Path(owned)
                self.assertEqual(path.resolve(), path)
                self.assertEqual(path.stat().st_mode & 0o777, 0o700)
                self.assertEqual(path.parent, real.resolve())

    def test_conformance_allocates_under_selected_portable_parent(self):
        import os
        import tempfile
        from unittest.mock import patch
        class StopAfterAllocation(Exception): pass
        with tempfile.TemporaryDirectory() as temp:
            parent = Path(temp).resolve()
            allocated = []
            real_mkdtemp = tempfile.mkdtemp
            def create(*, prefix, dir):
                self.assertEqual(Path(dir), parent)
                path = Path(real_mkdtemp(prefix=prefix, dir=dir)); allocated.append(path)
                self.assertEqual(path.stat().st_mode & 0o777, 0o700)
                return str(path)
            try:
                with patch.object(harness.supervisor, 'short_temp_parent', return_value=parent, create=True), patch.object(harness.tempfile, 'mkdtemp', side_effect=create), patch.object(harness.shutil, 'which', return_value='/available'), patch.object(harness.signal, 'signal'), patch.object(harness.sys, 'argv', ['conformance']), patch.dict(os.environ, dict(os.environ), clear=True), patch.object(harness.supervisor, 'Children', side_effect=StopAfterAllocation):
                    with self.assertRaises(StopAfterAllocation): harness.main()
                self.assertEqual(len(allocated), 1)
                self.assertEqual(allocated[0].parent, parent)
            finally:
                for p in allocated: p.rmdir()

if __name__ == '__main__':
    unittest.main()
