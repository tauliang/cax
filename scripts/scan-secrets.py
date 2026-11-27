#!/usr/bin/env python3
"""Scan release-candidate files without copying ignored private local state."""
import argparse
import hashlib
import json
import os
import re
from pathlib import Path
import shutil
import subprocess
import tempfile

ROOT=Path(__file__).resolve().parents[1]

# Only these historical evidence files contain maps of source paths to hashes.
# Redact only a verified current or explicitly fingerprinted historical digest;
# every other byte, including credential-shaped metadata, is still scanned.
DIGEST_MANIFESTS = frozenset({
 'docs/evidence/enrichment/E11.3-verification.json',
 'docs/evidence/enrichment/E12.1-verification.json',
 'docs/evidence/enrichment/E12.2/source-sha256.json',
 'docs/evidence/enrichment/E12.3/source-sha256-initial.json',
 'docs/evidence/enrichment/E12.3/source-sha256.json',
 'docs/evidence/enrichment/E12.3/fix-1/source-sha256-before-reservation.json',
 'docs/evidence/enrichment/E12.3/fix-1/source-sha256-first-pass.json',
 'docs/evidence/enrichment/E13.1/source-sha256.json',
 'docs/evidence/enrichment/E13.1/fix-1/source-sha256.json',
 'docs/evidence/enrichment/E13.2/source-sha256.json',
 'docs/evidence/enrichment/E13.2/native.json',
 'docs/evidence/enrichment/E13.2/compose.json',
})
DIGEST_LINE = re.compile(r'^(\s*"([^"\n]+)"\s*:\s*")([0-9a-f]{64})("[,]?\s*)$', re.MULTILINE)
APPROVED_DIGESTS = frozenset(json.loads((ROOT / 'scripts/approved-evidence-digests.json').read_text()))

def normalize_digest_metadata(root, name, text):
    if name not in DIGEST_MANIFESTS: return text
    def replace(match):
        path = Path(match.group(2))
        source = root / path
        if path.is_absolute() or '..' in path.parts or path.suffix != '.go' or not source.is_file() or not source.resolve().is_relative_to(root.resolve()): return match.group(0)
        digest = match.group(3)
        current = hashlib.sha256(source.read_bytes()).hexdigest()
        historical = hashlib.sha256((name + '\0' + str(path) + '\0' + digest).encode()).hexdigest()
        if digest != current and historical not in APPROVED_DIGESTS: raise ValueError('unapproved source digest in historical evidence: ' + name)
        return match.group(1) + '<sha256>' + match.group(4)
    return DIGEST_LINE.sub(replace,text)

def candidate_paths(root):
    raw=subprocess.check_output(['git','ls-files','--cached','--others','--exclude-standard','-z'],cwd=root)
    return sorted(set(os.fsdecode(x) for x in raw.split(b'\0') if x))

def copy_candidates(root, destination, paths):
    for name in paths:
        src=root/name
        if not src.exists(): raise ValueError('candidate file is missing: '+name)
        if src.is_symlink() or not src.is_file() or not src.resolve().is_relative_to(root.resolve()): raise ValueError('unsafe candidate path: '+name)
        target=destination/name
        target.parent.mkdir(parents=True,exist_ok=True)
        if name in DIGEST_MANIFESTS:
            target.write_text(normalize_digest_metadata(root,name,src.read_text()))
        else:
            shutil.copyfile(src,target)

def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--private-report',type=Path,help='optional new private redacted diagnostic JSON')
    args=parser.parse_args()
    base = '/private/tmp' if Path('/private/tmp').is_dir() else tempfile.gettempdir()
    with tempfile.TemporaryDirectory(prefix='cax-secret-scan-', dir=base) as tmp:
        dest=Path(tmp)/'candidate';dest.mkdir(mode=0o700)
        copy_candidates(ROOT,dest,candidate_paths(ROOT))
        report=Path(tmp)/'findings.json'
        cmd=['go','run','github.com/zricethezav/gitleaks/v8@v8.30.1','dir','--redact','--no-banner','--report-format','json','--report-path',str(report)]
        ignore=ROOT/'.gitleaksignore'
        if ignore.is_file(): cmd += ['--ignore-path',str(ignore)]
        result=subprocess.run(cmd+['.'],cwd=dest,capture_output=True,text=True)
        findings=json.loads(report.read_text()) if report.exists() else []
        if args.private_report:
            fd=os.open(args.private_report,os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
            with os.fdopen(fd,'w') as out: json.dump(findings,out)
        print('Candidate secret scan:', 'pass' if result.returncode==0 else f'failed ({len(findings)} redacted findings)')
        if result.returncode: raise SystemExit(1)

if __name__=='__main__':main()
