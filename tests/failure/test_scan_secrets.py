import importlib.util
import hashlib
import os
import secrets
import string
from pathlib import Path
import subprocess
import tempfile
from unittest import TestCase
spec=importlib.util.spec_from_file_location('scan',Path(__file__).resolve().parents[2]/'scripts/scan-secrets.py')
scan=importlib.util.module_from_spec(spec);spec.loader.exec_module(scan)
class CandidateScanTest(TestCase):
 def test_only_verified_source_digest_metadata_is_normalized(self):
  with tempfile.TemporaryDirectory() as tmp:
   root=Path(tmp); (root/'internal').mkdir(); (root/'internal/a.go').write_text('package a')
   current=hashlib.sha256((root/'internal/a.go').read_bytes()).hexdigest(); unknown='a'*64
   name='docs/evidence/enrichment/E12.2/source-sha256.json'
   text='  "internal/a.go": "'+current+'",\n  "internal/a.go": "'+unknown+'",\n  "api_key": "ghp_'+'b'*36+'"\n'
   with self.assertRaises(ValueError): scan.normalize_digest_metadata(root,name,text)
   verified=text.replace(unknown,current)
   actual=scan.normalize_digest_metadata(root,name,verified)
   self.assertEqual(actual.count('<sha256>'),2)
   self.assertIn('"api_key": "ghp_',actual)
   self.assertEqual(scan.normalize_digest_metadata(root,'src/other.json',text),text)
 def test_candidate_includes_untracked_and_excludes_ignored(self):
  with tempfile.TemporaryDirectory() as tmp:
   root=Path(tmp); subprocess.run(['git','init','-q'],cwd=root,check=True)
   (root/'.gitignore').write_text('private/\n'); (root/'private').mkdir(); (root/'private/key').write_text('ignored')
   (root/'candidate.txt').write_text('included')
   paths=scan.candidate_paths(root)
   self.assertIn('candidate.txt',paths); self.assertNotIn('private/key',paths)
   dest=root/'snapshot';dest.mkdir();scan.copy_candidates(root,dest,paths)
   self.assertTrue((dest/'candidate.txt').is_file());self.assertFalse((dest/'private/key').exists())

 def test_gitleaks_detects_untracked_forced_tracked_and_unapproved_digest_canaries(self):
  with tempfile.TemporaryDirectory(dir='/private/tmp' if Path('/private/tmp').is_dir() else None) as tmp:
   parent=Path(tmp); root=parent/'repo'; root.mkdir(); subprocess.run(['git','init','-q'],cwd=root,check=True)
   (root/'.gitignore').write_text('private/\nvar/\n'); (root/'.gitleaks.toml').write_text('[extend]\nuseDefault = true\n')
   (root/'private').mkdir(); (root/'var').mkdir(); (root/'internal/gateway').mkdir(parents=True)
   (root/'internal/gateway/assertions.go').write_text('package gateway')
   token=lambda: 'ghp_'+''.join(secrets.choice(string.ascii_letters+string.digits) for _ in range(36))
   (root/'candidate.txt').write_text('GITHUB_TOKEN='+token()+'\n'); (root/'private/ignored.txt').write_text('GITHUB_TOKEN='+token()+'\n')
   (root/'var/forced.txt').write_text('GITHUB_TOKEN='+token()+'\n'); subprocess.run(['git','add','-f','var/forced.txt'],cwd=root,check=True)
   manifest=root/'docs/evidence/enrichment/E12.2/source-sha256.json'; manifest.parent.mkdir(parents=True)
   unknown=secrets.token_hex(32); manifest.write_text('{\n  "internal/gateway/assertions.go": "'+unknown+'"\n}\n')
   snapshot=parent/'snapshot'; snapshot.mkdir()
   with self.assertRaises(ValueError): scan.copy_candidates(root,snapshot,scan.candidate_paths(root))
   self.assertIn(unknown,manifest.read_text())
   manifest.unlink()
   scan.copy_candidates(root,snapshot,scan.candidate_paths(root))
   self.assertFalse((snapshot/'private/ignored.txt').exists())
   report=parent/'redacted.json'
   result=subprocess.run(['go','run','github.com/zricethezav/gitleaks/v8@v8.30.1','dir','--redact','--no-banner','--report-format','json','--report-path',str(report),'.'],cwd=snapshot,capture_output=True,text=True,timeout=120)
   self.assertNotEqual(result.returncode,0,'synthetic canaries were not detected')
   import json
   paths={entry['File'] for entry in json.loads(report.read_text())}
   self.assertTrue({'candidate.txt','var/forced.txt'}.issubset(paths),paths)
