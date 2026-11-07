import importlib.util
from pathlib import Path
from unittest import TestCase
spec=importlib.util.spec_from_file_location('sampler',Path(__file__).resolve().parents[2]/'scripts/sample-performance.py')
sampler=importlib.util.module_from_spec(spec);spec.loader.exec_module(sampler)
class ProcessSamplingTest(TestCase):
 def test_selects_only_owned_database_descendants_and_explicit_processes(self):
  rows=sampler.parse_ps('10 1 1.0 100 0:01.00 Thu Nov  1 00:00:00 2026\n11 10 2.0 200 0:02.00 Thu Nov  1 00:00:00 2026\n12 11 3.0 300 0:03.00 Thu Nov  1 00:00:00 2026\n99 1 9.0 900 0:09.00 Thu Nov  1 00:00:00 2026\n')
  self.assertEqual(sampler.descendants(rows,10),{10,11,12})
  self.assertEqual(set(sampler.pick(rows,{10,99})),{10,99})
  self.assertNotIn(99,sampler.descendants(rows,10))
