import importlib.util
import json
import os
from pathlib import Path
from types import SimpleNamespace
from unittest import TestCase, mock

spec = importlib.util.spec_from_file_location('performance_audit', Path(__file__).resolve().parents[2] / 'scripts/performance-audit.py')
audit = importlib.util.module_from_spec(spec)
spec.loader.exec_module(audit)

class PerformanceAuditTest(TestCase):
    def test_counts_four_agencies_in_actual_phase_window_without_inferred_cache_hits(self):
        import tempfile
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            env = root / 'database.env'
            env.write_text(''.join(f'CAX_AGENCY_{letter}_DSN=postgresql://u:p@127.0.0.1:5432/{letter}?sslmode=disable\n' for letter in 'ABCD'))
            env.chmod(0o600)
            report = root / 'report.json'
            report.write_text(json.dumps({'phases': [{'name': 'warm', 'started_at': '2026-01-01T00:00:00Z', 'ended_at': '2026-01-01T00:10:00Z', 'successes': 3, 'elapsed_seconds': 600}]}))
            output = root / 'result.json'
            calls = []
            def query(*args, **kwargs):
                calls.append((kwargs['env']['PGDATABASE'], kwargs['input']))
                return SimpleNamespace(returncode=0, stdout='2\n')
            with mock.patch('sys.argv', ['audit', '--report', str(report), '--database-env', str(env), '--output', str(output)]), mock.patch.object(audit.subprocess, 'run', side_effect=query):
                audit.main()
            result = json.loads(output.read_text())['phases'][0]
            self.assertEqual(set(result['agency_status_decisions']), {'agency-a', 'agency-b', 'agency-c', 'agency-d'})
            self.assertEqual(result['total_persisted_status_decisions'], 8)
            self.assertNotIn('cache_or_coalescing_hits_inferred', result)
            self.assertTrue(all('00:00:00' in sql and '00:10:00' in sql for _, sql in calls))
