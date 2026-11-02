"""Docker itself evaluates the allowlist against synthetic files only."""
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

REPO = Path(__file__).resolve().parents[2]

class DockerContextTests(unittest.TestCase):
    def test_synthetic_private_files_never_enter_build_context(self):
        with tempfile.TemporaryDirectory(prefix='cax-context-') as tmp:
            root = Path(tmp)/'context'
            root.mkdir()
            shutil.copy2(REPO/'.dockerignore', root/'.dockerignore')
            allowed = ['go.mod', 'go.sum', 'web/package.json', 'web/package-lock.json',
                       'web/src/App.tsx', 'agency-web/src/App.tsx', 'internal/agency/policy.rego',
                       'internal/agency/migrations/001_reviewers.sql', 'cmd/cax/main.go', 'api/public.yaml']
            private = ['password.txt', 'credentials.json', 'private/state/credential',
                       'web/operator-token', 'web/credentials.json', 'web/.env.local',
                       'agency-web/private.env', 'agency-web/keys/client.pem',
                       'agency-web/node_modules/secret', 'agency-web/dist/secret',
                       'agency-web/coverage/secret', 'internal/agency/credentials.json',
                       'cmd/cax/runtime.env', 'deploy/local-secret', 'var-arbitrary/data',
                       'web/src/keys.pem', 'api/provider-key.key']
            for name in allowed+private:
                target=root/name
                target.parent.mkdir(parents=True, exist_ok=True)
                target.write_text('SYNTHETIC-CONTEXT-SENTINEL')
            (root/'Dockerfile').write_text('FROM scratch\nCOPY . /\n')
            result=subprocess.run(['docker','build','--output',f'type=local,dest={Path(tmp)/"output"}',str(root)], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            for name in allowed:
                self.assertTrue((Path(tmp)/'output'/name).is_file(), name)
            for name in private:
                self.assertFalse((Path(tmp)/'output'/name).exists(), 'secret admitted: '+name)
