import importlib.util
from pathlib import Path
from unittest import TestCase
spec=importlib.util.spec_from_file_location('summary',Path(__file__).resolve().parents[2]/'scripts/summarize-performance.py')
summary=importlib.util.module_from_spec(spec); spec.loader.exec_module(summary)
class SampleSummaryTest(TestCase):
 def test_only_declared_app_processes_contribute_to_rss(self):
  report={'phases':[{'name':'warm','started_at':'2026-01-01T00:00:00Z','ended_at':'2026-01-01T00:01:00Z'}]}
  meta={'environment':{'app_processes':{'a':1,'b':2},'excluded_processes':{'fixture-idp':3}}}
  samples=[{'at_utc':'2026-01-01T00:00:00Z','status':0,'ps':'1 1 100 0:01.00\n2 2 200 0:02.00\n3 3 900 0:03.00\n'}, {'at_utc':'2026-01-01T00:01:00Z','status':0,'ps':'1 1 110 0:02.00\n2 2 210 0:04.00\n3 3 950 0:04.00\n'}]
  item=summary.summarize(report,meta,samples,[])['phases'][0]
  self.assertEqual(item['max_sampled_app_rss_kib'],320)
  self.assertEqual(item['max_sampled_fixture_provider_rss_kib'],950)
  self.assertEqual(item['observed_app_cpu_percent'],5)
  self.assertFalse(summary.summarize(report,meta,[],[])['phases'][0]['all_expected_pids_present'])

 def test_reports_excluded_postgres_and_load_cpu_samples(self):
  report={'phases':[{'name':'warm','started_at':'2026-01-01T00:00:00Z','ended_at':'2026-01-01T00:01:00Z'}]}
  meta={'environment':{'app_processes':{'a':1},'excluded_processes':{'fixture-idp':3}}}
  points=[{'at_utc':'2026-01-01T00:00:30Z','ps_status':0,'postgres_tree':[{'pcpu':2.0,'rss_kib':100},{'pcpu':3.0,'rss_kib':200}], 'load_tool':[{'pcpu':4.0,'rss_kib':50}], 'load_tool_processes_found':1}]
  item=summary.summarize(report,meta,[],points)['phases'][0]
  self.assertEqual(item['max_sampled_postgres_ps_cpu_percent_sum'],5)
  self.assertEqual(item['max_sampled_load_tool_ps_cpu_percent_sum'],4)
