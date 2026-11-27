#!/usr/bin/env python3
"""Human-assisted registered Login.gov profile. No account provisioning or MFA automation."""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import signal
import subprocess
import sys
import tempfile

repo=Path(__file__).resolve().parents[1]
spec=importlib.util.spec_from_file_location('native_real',repo/'scripts/native-local.py')
native=importlib.util.module_from_spec(spec);spec.loader.exec_module(native)


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root',type=Path,required=True)
    parser.add_argument('--base',type=int,required=True)
    parser.add_argument('--pgport',type=int,required=True)
    parser.add_argument('--project',required=True)
    parser.add_argument('--evidence',type=Path,required=True)
    parser.add_argument('--allow-local-agency-controls',action='store_true',required=True)
    parser.add_argument('--claim-report',action='store_true',help='Record one sanitized claim type summary after successful token validation')
    args=parser.parse_args()
    cancellation=native.Cancellation()
    signal.signal(signal.SIGTERM,cancellation.signal);signal.signal(signal.SIGINT,cancellation.signal)
    os.umask(0o077)
    if not args.root.exists() or not (args.root/'config.jws').is_file():raise ValueError('Existing registered signed profile required; this script does not provision provider configuration')
    root=native.private_root(args.root);native.reject_running(root)
    # This executable is isolated before compilation. No shared bin/dist, no
    # settings file, account lookup, browser automation or provider request.
    with tempfile.TemporaryDirectory(prefix='cax-real-profile-check-') as temporary:
        binary=str(Path(temporary)/'devsetup')
        env={key:os.environ[key] for key in ('PATH','HOME','TMPDIR') if key in os.environ};env['GOCACHE']='/tmp/cax-go-cache'
        class Inspector:
            run_setup=native.Stack.run_setup
        inspector=Inspector();inspector.group=native.Children(Path(temporary));inspector.cancellation=cancellation
        try:inspector.run_setup('inspect-build',['go','build','-trimpath','-o',binary,'./cmd/devsetup'],env)
        finally:inspector.group.close()
        result=subprocess.run([binary,'--inspect-local','--keys-dir',str(root/'keys'),'--manifest-file',str(root/'config.jws')],env={'PATH':os.environ['PATH']},capture_output=True,text=True,check=True)
        if json.loads(result.stdout)['profile']!='logingov-real':raise ValueError('Registered Login.gov profile required; fixture profile rejected')
    evidence={'profile':'actual-logingov-sandbox','human_mfa':'pending','logout_relogin':'pending','second_authorized_account':'pending','account_creation':'never performed','fixture_identity_evidence_time_controls':'disabled','agency_controls':'explicit local owned-request decisions and delivery faults only'}
    with args.evidence.open('x') as output:json.dump(evidence,output,indent=2)
    report_dir=Path(tempfile.mkdtemp(prefix='claim-observation-',dir=root)) if args.claim_report else None
    stack=native.NativeStack(root,args.base,args.pgport,'logingov','',cancellation,args.project,True,claim_report_dir=report_dir)
    try:
        cancellation.starting=False;cancellation.check()
        print(f'Open http://cax.localhost:{args.base} and complete Login.gov sign-in and MFA yourself.',flush=True)
        if report_dir is not None:
            print(f'After successful token validation, read the claim type summary at {report_dir / "logingov-claim-presence.json"}.',flush=True)
        print('Request access as the signed-in applicant, then make an explicit reviewer decision. No email-derived subject or fixture enrollment is available.',flush=True)
        print('Evidence remains pending until a human records observations. Ctrl-C stops only this launcher\'s acquired processes.',flush=True)
        import time
        while True:
            for name,child in stack.group.children.items():
                if not name.startswith('setup-') and child.poll() is not None:raise RuntimeError('Owned service stopped')
            time.sleep(.25)
    except (KeyboardInterrupt,native.StartupCancelled):pass
    finally:
        cancellation.starting=True;stack.close()

if __name__=='__main__':
    try:main()
    except Exception:
        print('Real-profile launch rejected or failed; existing configuration, provider accounts and private keys are preserved.',file=sys.stderr)
        raise SystemExit(1)
