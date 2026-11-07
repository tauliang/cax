"""Reject silent data changes while allowing the documented one-time grant cap."""
import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location('legacy_preservation', Path(__file__).resolve().parents[2] / 'scripts/check-legacy-compose-preservation.py')
legacy = importlib.util.module_from_spec(spec)
spec.loader.exec_module(legacy)

class LegacyPreservationTests(unittest.TestCase):
    def test_legacy_cap_uses_original_update_and_preserves_fixed_and_terminal_expiry(self):
        rows = [
            {'account_id':'a','state':'active','updated_at':'2026-10-01T12:00:00+00:00','expires_at':None},
            {'account_id':'b','state':'suspended','updated_at':'2026-10-02T12:00:00+00:00','expires_at':None},
            {'account_id':'c','state':'active','updated_at':'2026-10-01T12:00:00+00:00','expires_at':'2026-09-30T12:00:00Z'},
            {'account_id':'d','state':'revoked','updated_at':'2026-10-01T12:00:00+00:00','expires_at':None},
        ]
        projected = legacy.expected_projection('grants', rows, 1)
        self.assertEqual([r['expires_at'] for r in projected], ['2026-10-02T12:00:00+00:00','2026-10-03T12:00:00+00:00','2026-09-30T12:00:00+00:00',None])
        self.assertIsNone(rows[0]['expires_at'], 'comparison must not mutate its baseline')
        self.assertIsNone(legacy.expected_projection('grants', rows, 3)[0]['expires_at'], 'a later restart must not apply the migration again')

    def test_preservation_rejects_lost_rows_changed_values_and_unexpected_extra_rows(self):
        before = {'columns':['id','state'], 'rows':[{'id':'r1','state':'pending'}]}
        legacy.assert_projection('requests', before, [{'id':'r1','state':'pending','version':1}], 1)
        for rows in ([], [{'id':'r1','state':'denied'}], [{'id':'r1','state':'pending'},{'id':'r2','state':'pending'}]):
            with self.assertRaises(RuntimeError): legacy.assert_projection('requests', before, rows, 1)

    def test_changed_nonnull_expiry_and_migration_time_renewal_are_rejected(self):
        before = {'columns':['account_id','state','updated_at','expires_at'], 'rows':[{'account_id':'a','state':'active','updated_at':'2026-10-01T12:00:00Z','expires_at':None}]}
        after = [{'account_id':'a','state':'active','updated_at':'2026-10-01T12:00:00+00:00','expires_at':'2026-10-02T12:00:00+00:00','version':1}]
        legacy.assert_projection('grants', before, after, 1)
        after[0]['expires_at']='2026-11-02T12:00:00Z'
        with self.assertRaises(RuntimeError): legacy.assert_projection('grants', before, after, 1)

    def test_preexisting_fixed_expiry_is_never_changed(self):
        before = {'columns':['account_id','state','updated_at','expires_at'], 'rows':[{'account_id':'a','state':'active','updated_at':'2026-10-01T12:00:00Z','expires_at':'2026-10-01T13:00:00Z'}]}
        after = [{'account_id':'a','state':'active','updated_at':'2026-10-01T12:00:00Z','expires_at':'2026-10-02T12:00:00Z'}]
        with self.assertRaises(RuntimeError): legacy.assert_projection('grants', before, after, 1)
