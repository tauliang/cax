"""A rebuilt namespace holder must not strand old stopped dependent containers."""
import importlib.util
from pathlib import Path
import unittest
from unittest.mock import patch

REPO = Path(__file__).resolve().parents[2]
spec = importlib.util.spec_from_file_location('legacy_recreation', REPO/'scripts/compose-legacy.py')
legacy = importlib.util.module_from_spec(spec); spec.loader.exec_module(legacy)

class LegacyRecreationTests(unittest.TestCase):
    def test_verified_stopped_dependents_are_removed_but_holder_and_unrelated_survive(self):
        inventory = {'holder','database','agency','unrelated'}
        state = {'containers':[
            {'id':'holder','running':False,'labels':{'com.docker.compose.service':'cax'}},
            {'id':'database','running':False,'labels':{'com.docker.compose.service':'postgres'}},
            {'id':'agency','running':False,'labels':{'com.docker.compose.service':'agency-a'}},
        ]}
        def docker(*args):
            if args[:2] != ('container','rm') or len(args)!=3: raise AssertionError('unexpected Docker mutation')
            inventory.remove(args[2])
        with patch.object(legacy,'validate',return_value=state), patch.object(legacy.own,'docker',side_effect=docker):
            legacy.prepare_recreation(Path('/owned'))
        self.assertEqual(inventory, {'holder','unrelated'})

    def test_running_or_unverified_state_refuses_before_any_removal(self):
        def no_remove(*args): raise AssertionError('must refuse before removal')
        with patch.object(legacy.own,'docker',side_effect=no_remove):
            with patch.object(legacy,'validate',side_effect=ValueError('foreign resource')):
                with self.assertRaises(ValueError): legacy.prepare_recreation(Path('/owned'))
            with patch.object(legacy,'validate',return_value={'containers':[{'id':'running','running':True}]}):
                with self.assertRaises(ValueError): legacy.prepare_recreation(Path('/owned'))
