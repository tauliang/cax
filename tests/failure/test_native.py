import importlib.util
from pathlib import Path
import os
import subprocess
import tempfile
import unittest
from supervisor import short_temp_parent

REPO=Path(__file__).resolve().parents[2]

class NativeStartupTests(unittest.TestCase):
    def test_running_database_is_refused_before_build_or_signal(self):
        with tempfile.TemporaryDirectory(prefix='cax-t14-native-',dir=short_temp_parent()) as tmp:
            root=Path(tmp)/'state';root.mkdir(mode=0o700)
            binary=Path(tmp)/'devsetup'
            subprocess.run(['go','build','-o',str(binary),'./cmd/devsetup'],cwd=REPO,env={**os.environ,'GOCACHE':'/tmp/cax-go-cache'},check=True)
            subprocess.run([str(binary),'--local-fixture','--keys-dir',str(root/'keys'),'--manifest-file',str(root/'config.jws')],cwd=REPO,check=True,stdout=subprocess.DEVNULL)
            db=root/'postgres'
            subprocess.run(['initdb','-D',str(db),'--no-locale','--auth=trust'],check=True,stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
            import socket
            with socket.socket() as reserve:
                reserve.bind(('127.0.0.1',0));port=reserve.getsockname()[1]
            pg=subprocess.Popen(['postgres','-D',str(db),'-h','127.0.0.1','-p',str(port),'-k',str(root)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
            try:
                import time
                for _ in range(100):
                    if subprocess.run(['pg_isready','-h','127.0.0.1','-p',str(port)],stdout=subprocess.DEVNULL).returncode==0:break
                    time.sleep(.05)
                before=(db/'postmaster.pid').read_bytes()
                result=subprocess.run(['bash','scripts/dev.sh'],cwd=REPO,env={**os.environ,'CAX_LOCAL_DIR':str(root),'CAX_PG_PORT':str(port),'GOCACHE':'/tmp/cax-go-cache'},capture_output=True,text=True,timeout=30)
                self.assertNotEqual(result.returncode,0)
                self.assertFalse((root/'bin').exists(),'running project was mutated before rejection')
                self.assertEqual((db/'postmaster.pid').read_bytes(),before)
                self.assertIsNone(pg.poll(),'pre-existing database was stopped')
            finally:
                pg.terminate();pg.wait(timeout=10)

    def test_symlink_state_is_refused_without_writing_target(self):
        with tempfile.TemporaryDirectory(prefix='cax-t14-link-',dir=short_temp_parent()) as tmp:
            root=Path(tmp);target=root/'target';target.mkdir(mode=0o700);link=root/'link';link.symlink_to(target)
            fake=root/'tools';fake.mkdir();(fake/'go').write_text('#!/bin/sh\nexit 1\n');(fake/'go').chmod(0o700)
            result=subprocess.run(['bash','scripts/dev.sh'],cwd=REPO,env={**os.environ,'PATH':str(fake)+':'+os.environ['PATH'],'CAX_LOCAL_DIR':str(link),'GOCACHE':'/tmp/cax-go-cache'},capture_output=True,text=True,timeout=30)
            self.assertNotEqual(result.returncode,0)
            self.assertEqual(list(target.iterdir()),[])

    def test_partial_provision_failure_stops_only_acquired_database(self):
        spec=importlib.util.spec_from_file_location('native_local',REPO/'scripts/native-local.py')
        m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
        with tempfile.TemporaryDirectory(prefix='cax-t14-partial-',dir=short_temp_parent()) as tmp:
            root=Path(tmp)/'stack'
            observed=[]
            class Failing(m.NativeStack):
                def run_setup(self,name,*args,**kwargs):
                    super().run_setup(name,*args,**kwargs)
                    if name=='database-provision':
                        observed.append(self.group.children['postgres'])
                        self.assert_running=self.group.children['postgres'].poll() is None
                        raise RuntimeError('injected post-provision failure')
            sibling=subprocess.Popen(['sleep','60'])
            try:
                with self.assertRaisesRegex(RuntimeError,'post-provision'):
                    Failing(root,47080,59436,'synthetic','synthetic-validated-v1',m.Cancellation())
                self.assertEqual(len(observed),1)
                self.assertIsNotNone(observed[0].poll())
                self.assertIsNone(sibling.poll())
                self.assertFalse((root/'postgres/postmaster.pid').exists())
                import json
                self.assertTrue(json.loads((root/'stopped.json').read_text())['cleanup_complete'])
            finally:
                sibling.terminate();sibling.wait(timeout=5)
                if observed and observed[0].poll() is None:
                    observed[0].terminate();observed[0].wait(timeout=10)

    def test_unknown_existing_state_is_preserved(self):
        with tempfile.TemporaryDirectory(prefix='cax-t14-unknown-',dir=short_temp_parent()) as tmp:
            root=Path(tmp)
            (root/'unrelated').write_text('preserve me')
            original={p.name:p.read_bytes() for p in root.iterdir()}
            result=subprocess.run(['bash','scripts/dev.sh'],cwd=REPO,env={**os.environ,'CAX_LOCAL_DIR':str(root),'GOCACHE':'/tmp/cax-go-cache'},capture_output=True,text=True,timeout=30)
            self.assertNotEqual(result.returncode,0)
            self.assertEqual({p.name:p.read_bytes() for p in root.iterdir() if p.is_file()},original)
            self.assertEqual({p.name for p in root.iterdir()},set(original))
