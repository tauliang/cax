import importlib.util
import json
from pathlib import Path
import signal
import subprocess
import sys
import tempfile
import unittest
from supervisor import short_temp_parent
from unittest.mock import patch

REPO=Path(__file__).resolve().parents[2]

class FixtureDriverCleanupTests(unittest.TestCase):
    def test_partial_sentinel_setup_failure_still_verifies_and_cleans_owned_volume(self):
        spec=importlib.util.spec_from_file_location('fixture_driver',REPO/'scripts/scenario-fixture.py')
        m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
        with tempfile.TemporaryDirectory(dir=short_temp_parent()) as temp:
            root=Path(temp)/'state';evidence=Path(temp)/'evidence'
            calls=[];nonce=''
            def docker(*args):
                nonlocal nonce
                calls.append(args)
                if args[:2]==('volume','create'):
                    nonce=args[3].split('=',1)[1];return args[-1]
                if args[0]=='run':raise RuntimeError('injected sentinel writer failure')
                if args[:2]==('volume','inspect'):
                    # Repeated termination during cleanup must not abort it.
                    m.CANCEL.signal(signal.SIGTERM,None)
                    return json.dumps([{'Labels':{'org.cax.test.run':nonce}}])
                if args[:2]==('volume','rm'):return args[-1]
                raise AssertionError(args)
            old={sig:signal.getsignal(sig) for sig in (signal.SIGTERM,signal.SIGINT)}
            try:
                with patch.object(sys,'argv',['fixture','--mode','native','--root',str(root),'--project','cax-test','--base','53080','--evidence',str(evidence),'--exercise-reset']),patch.object(m,'docker',side_effect=docker),patch.object(m,'assets',return_value={}),patch.object(m,'source',return_value={}),patch.object(m,'run',return_value=subprocess.CompletedProcess([],0,'test-head')):
                    with self.assertRaisesRegex(RuntimeError,'injected sentinel'):m.main()
            finally:
                for sig,handler in old.items():signal.signal(sig,handler)
            self.assertEqual(calls[-1][:2],('volume','rm'))
            self.assertFalse(root.exists())
            result=json.loads((evidence/'provenance.json').read_text())
            self.assertFalse(result['cleanup_complete'])
            self.assertEqual(result['cleanup_errors'],[])

    def test_helper_command_uses_selected_canonical_temporary_parent(self):
        spec=importlib.util.spec_from_file_location('fixture_driver_portable',REPO/'scripts/scenario-fixture.py')
        m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
        with tempfile.TemporaryDirectory() as temp:
            parent=Path(temp).resolve()
            real=tempfile.mkdtemp
            observed=[]
            def allocate(*,prefix,dir):
                self.assertEqual(Path(dir),parent)
                path=Path(real(prefix=prefix,dir=dir));observed.append(path)
                self.assertEqual(path.stat().st_mode & 0o777,0o700)
                return str(path)
            with patch.object(m,'short_temp_parent',return_value=parent,create=True),patch.object(m.tempfile,'mkdtemp',side_effect=allocate):
                result=m.run([sys.executable,'-c','print("portable-fixture")'])
            self.assertEqual(result.stdout.strip(),'portable-fixture')
            self.assertEqual(len(observed),1)
            self.assertFalse(observed[0].exists())
