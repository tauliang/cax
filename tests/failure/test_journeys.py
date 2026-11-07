import importlib.util
from pathlib import Path
from unittest import TestCase
spec = importlib.util.spec_from_file_location('journeys', Path(__file__).resolve().parents[2] / 'scripts/journeys.py')
journeys = importlib.util.module_from_spec(spec)
spec.loader.exec_module(journeys)

class JourneyCountsTest(TestCase):
    def test_requires_expected_pass_count_and_rejects_skips_or_flakes(self):
        journeys.validate_counts({'expected': 2, 'skipped': 0, 'unexpected': 0, 'flaky': 0}, 2)
        for stats in ({'expected': 1, 'skipped': 1, 'unexpected': 0, 'flaky': 0}, {'expected': 2, 'skipped': 0, 'unexpected': 0, 'flaky': 1}, {'expected': 0, 'skipped': 0, 'unexpected': 0, 'flaky': 0}):
            with self.assertRaises(RuntimeError): journeys.validate_counts(stats, 2)
