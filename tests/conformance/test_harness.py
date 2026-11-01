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

if __name__ == '__main__':
    unittest.main()
