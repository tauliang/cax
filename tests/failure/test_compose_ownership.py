import importlib.util
from pathlib import Path
import unittest

REPO=Path(__file__).resolve().parents[2]

class ComposeOwnershipTests(unittest.TestCase):
    def test_all_resource_types_and_mounts_require_owned_identity(self):
        path=REPO/'scripts/compose-ownership.py'
        self.assertTrue(path.exists(),'signed full-resource ownership helper is absent')
        spec=importlib.util.spec_from_file_location('compose_ownership',path)
        m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
        project={'root':'/private/tmp/owned','project':'cax-owned','run_id':'a'*64,'resources':[],'profile':'fixture'}
        labels={'com.docker.compose.project':'cax-owned','org.cax.local.state':'/private/tmp/owned','org.cax.local.run':'a'*64}
        container={'id':'a'*64,'name':'/cax-owned-cax-1','labels':{**labels,'com.docker.compose.service':'cax'},'running':False,'mounts':[{'Type':'bind','Source':'/private/tmp/owned/layouts/cax','Destination':'/run/cax','RW':False},{'Type':'bind','Source':'/private/tmp/owned/config','Destination':'/run/config','RW':False}],'networks':{'cax-owned_local':{}},'network_mode':'cax-owned_local'}
        network={'Id':'b'*64,'Name':'cax-owned_local','Labels':labels,'Containers':{},'Driver':'bridge'}
        volume={'Name':'cax-owned_postgres','Labels':labels,'Driver':'local','Options':None}
        image={'Id':'sha256:'+'e'*64,'Name':'cax-owned-cax:local','Labels':{'org.cax.local.project':'cax-owned','org.cax.local.run':'a'*64}}
        snapshot={'containers':[container],'networks':[network],'volumes':[volume],'images':[image]}
        with self.assertRaises(ValueError):m.validate(project,snapshot,False)
        inventory=m.validate(project,snapshot,True)
        self.assertEqual(len(inventory),4)
        project['resources']=inventory
        m.validate(project,snapshot,False)
        import copy
        desktop=copy.deepcopy(snapshot)
        desktop['containers'][0]['mounts'][0]['Source']='/host_mnt/private/tmp/owned/layouts/cax'
        with self.assertRaises(ValueError):m.validate(project,desktop,False)
        desktop['desktop_alias']=True
        m.validate(project,desktop,False)
        desktop['containers'][0]['mounts'][0]['Source']='/host_mnt/private/tmp/foreign/layouts/cax'
        with self.assertRaises(ValueError):m.validate(project,desktop,False)
        for kind,key,value in [('containers','labels',{}),('networks','Labels',{}),('volumes','Labels',{}),('containers','mounts',[]),('volumes','Options',{'device':'/foreign'}),('containers','id','c'*64),('images','Labels',{}),('images','Name','foreign-cax:local'),('images','Id','sha256:'+'f'*64)]:
            changed=copy.deepcopy(snapshot);changed[kind][0][key]=value
            with self.assertRaises(ValueError,msg=f'{kind}/{key}'):m.validate(project,changed,False)
        changed=copy.deepcopy(snapshot);changed['containers'][0]['mounts'][0]['Source']='/private/tmp/foreign'
        with self.assertRaises(ValueError):m.validate(project,changed,False)
