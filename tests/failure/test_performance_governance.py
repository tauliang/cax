import base64
import importlib.util
import json
from pathlib import Path
import tempfile
from types import SimpleNamespace
from unittest import TestCase, mock

spec = importlib.util.spec_from_file_location('performance_governance', Path(__file__).resolve().parents[2] / 'scripts/performance-governance.py')
governance = importlib.util.module_from_spec(spec)
spec.loader.exec_module(governance)

class FixtureGuardTest(TestCase):
    def test_rejects_nonlocal_provider_even_with_valid_signature(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp).resolve()
            (root/'bin').mkdir(); (root/'keys').mkdir()
            for path in (root/'bin/devsetup', root/'ready.json', root/'democtl'): path.touch()
            payload = base64.urlsafe_b64encode(json.dumps({'mode':'local','csp_id':'logingov','upstream':{'issuer':'https://idp.int.identitysandbox.gov'}}).encode()).decode().rstrip('=')
            (root/'config.jws').write_text('header.'+payload+'.signature')
            with mock.patch.object(governance.subprocess, 'run', return_value=SimpleNamespace(returncode=0)):
                with self.assertRaises(ValueError): governance.verify_fixture(root)
