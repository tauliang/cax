import importlib.util
from pathlib import Path
import os
import subprocess
import shutil
import tempfile
import unittest

REPO = Path(__file__).resolve().parents[2]

class AssetIsolationTests(unittest.TestCase):
    def test_gzip_writes_only_explicit_build_output(self):
        with tempfile.TemporaryDirectory() as tmp:
            output = Path(tmp)/'citizen'
            (output/'assets').mkdir(parents=True)
            (output/'assets/app.js').write_text('console.log("owned")')
            script = Path(tmp)/'web/scripts/compress.mjs'
            script.parent.mkdir(parents=True)
            shutil.copy2(REPO/'web/scripts/compress.mjs', script)
            shared = Path(tmp)/'web/dist'
            (shared/'assets').mkdir(parents=True)
            (shared/'assets/sentinel.js').write_text('unrelated shared asset')
            before = {str(p): (p.stat().st_mtime_ns, p.stat().st_size) for p in shared.rglob('*') if p.is_file()}
            subprocess.run(['node', str(script)], cwd=tmp,
                           env={**os.environ, 'CAX_BUILD_OUT_DIR': str(output)}, check=True)
            self.assertTrue((output/'assets/app.js.gz').is_file(), 'gzip must use owned output')
            after = {str(p): (p.stat().st_mtime_ns, p.stat().st_size) for p in shared.rglob('*') if p.is_file()}
            self.assertEqual(before, after, 'shared assets were mutated')

    def test_both_builds_use_private_outputs_and_preserve_shared_assets(self):
        with tempfile.TemporaryDirectory() as tmp:
            outputs = Path(tmp)
            shared = [REPO/'web/dist', REPO/'agency-web/dist']
            before = {str(p): (p.stat().st_mtime_ns, p.read_bytes()) for d in shared for p in d.rglob('*') if p.is_file()}
            for ui in ('web', 'agency-web'):
                env = {**os.environ, 'CAX_BUILD_OUT_DIR': str(outputs/ui), 'FORCE_COLOR':'0'}
                env.pop('NO_COLOR', None)
                result = subprocess.run(['npm', '--prefix', ui, 'run', 'build'], cwd=REPO, env=env, capture_output=True, text=True)
                self.assertEqual(result.returncode, 0, result.stdout+result.stderr)
                self.assertTrue((outputs/ui/'index.html').is_file())
                self.assertTrue(list((outputs/ui/'assets').glob('*.js')))
            self.assertTrue(list((outputs/'web/assets').glob('*.js.gz')))
            after = {str(p): (p.stat().st_mtime_ns, p.read_bytes()) for d in shared for p in d.rglob('*') if p.is_file()}
            self.assertEqual(before, after)
