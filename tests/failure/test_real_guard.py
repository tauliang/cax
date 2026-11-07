import hashlib
import os
from pathlib import Path
import subprocess
import tempfile
import unittest
from supervisor import short_temp_parent

REPO=Path(__file__).resolve().parents[2]

class RealProfileGuardTests(unittest.TestCase):
    def test_human_script_rejects_fixture_without_provider_requests_or_mutating_state(self):
        with tempfile.TemporaryDirectory(prefix='cax-t14-real-guard-',dir=short_temp_parent()) as temporary:
            parent=Path(temporary);root=parent/'fixture';root.mkdir(mode=0o700)
            binary=parent/'devsetup'
            env={key:os.environ[key] for key in ('PATH','HOME','TMPDIR') if key in os.environ};env['GOCACHE']='/tmp/cax-go-cache'
            subprocess.run(['go','build','-o',str(binary),'./cmd/devsetup'],cwd=REPO,env=env,check=True,capture_output=True)
            subprocess.run([str(binary),'--local-fixture','--provider','synthetic','--synthetic-profile','synthetic-validated-v1','--base-port','53080','--keys-dir',str(root/'keys'),'--manifest-file',str(root/'config.jws')],env={'PATH':os.environ['PATH']},check=True,capture_output=True)
            snapshot=lambda:{str(p.relative_to(root)):hashlib.sha256(p.read_bytes()).hexdigest() for p in root.rglob('*') if p.is_file()}
            before=snapshot()
            result=subprocess.run(['python3','scripts/scenario-real.py','--root',str(root),'--project','real-guard','--base','53080','--pgport','59438','--evidence',str(parent/'evidence.json'),'--allow-local-agency-controls'],cwd=REPO,env=env,capture_output=True,text=True,timeout=60)
            self.assertNotEqual(result.returncode,0)
            self.assertEqual(snapshot(),before)
            self.assertFalse((root/'postgres').exists())
            self.assertFalse((parent/'evidence.json').exists())

    def test_operator_wrapper_excludes_provider_and_database_credentials(self):
        import json
        with tempfile.TemporaryDirectory(prefix='cax-t14-role-',dir=short_temp_parent()) as temporary:
            root=Path(temporary);(root/'bin').mkdir()
            (root/'local.env').write_text("export CAX_MODE='local'\nexport CAX_OPERATOR_TOKEN_A='synthetic-operator-only'\nexport LOGIN_GOV_PRIVATE_KEY_FILE='synthetic-gateway-only'\nexport CAX_AGENCY_A_DSN='synthetic-db-only'\n")
            (root/'local.env').chmod(0o600)
            binary=root/'bin/democtl';binary.write_text('#!/usr/bin/env python3\nimport os,json\nprint(json.dumps(dict(os.environ)))\n');binary.chmod(0o700)
            result=subprocess.run(['python3','scripts/local-operator.py',str(root),'scenario','inspect'],cwd=REPO,env={**os.environ,'UNRELATED_SECRET':'synthetic-parent-only'},capture_output=True,text=True,check=True)
            values=json.loads(result.stdout)
            self.assertEqual(values['CAX_OPERATOR_TOKEN_A'],'synthetic-operator-only')
            for key in ('LOGIN_GOV_PRIVATE_KEY_FILE','CAX_AGENCY_A_DSN','UNRELATED_SECRET'):
                self.assertNotIn(key,values)
