import importlib.util
from pathlib import Path
from unittest import TestCase
spec = importlib.util.spec_from_file_location('validate_performance', Path(__file__).resolve().parents[2] / 'scripts/validate-performance.py')
validate = importlib.util.module_from_spec(spec)
spec.loader.exec_module(validate)

class WorkloadValidationTest(TestCase):
    def test_rejects_unavailable_or_short_warm_phase(self):
        report = {'local_fixture_only':True, 'requested_rps':20, 'setup':{'requested':200,'authenticated':200,'failures':0,'warmup_failures':0,'warmup_unavailable':0}, 'cleanup_failures':0, 'bundle_sessions':{'a':40,'b':40,'c':40,'d':40,'e':40}, 'phases':[{'name':'warmed_cache','planned_seconds':600,'elapsed_seconds':600,'elapsed_clock':'monotonic','started_at':'2026-01-01T00:00:00Z','ended_at':'2026-01-01T00:10:00Z','drained_at':'2026-01-01T00:10:01Z','scheduled':12000,'completed':12000,'successes':12000,'failures':0,'dropped':0,'unavailable_responses':0,'p95_ms':200,'samples':[{'response_body_bytes':1}]*12000}, {'name':'uncached','planned_seconds':60,'elapsed_seconds':60,'elapsed_clock':'monotonic','started_at':'2026-01-01T00:10:00Z','ended_at':'2026-01-01T00:11:00Z','drained_at':'2026-01-01T00:11:01Z','scheduled':1200,'completed':1200,'successes':1200,'failures':0,'dropped':0,'unavailable_responses':0,'p95_ms':500,'samples':[{'response_body_bytes':1}]*1200}]}
        values={'cache_hits':0,'cache_misses':0,'fetch_executions':0,'agency_http_attempts':0}
        after={'cache_hits':10,'cache_misses':5,'fetch_executions':5,'agency_http_attempts':5}
        report['performance_metrics']=[{'name':name,'before':{'at':start,'services':{k:dict(values) for k in 'abcd'}},'after':{'at':end,'services':{k:dict(after) for k in 'abcd'}}} for name,start,end in [('warmed_cache','2025-12-31T23:59:59Z','2026-01-01T00:10:02Z'),('uncached','2026-01-01T00:09:59Z','2026-01-01T00:11:02Z')]]
        self.assertTrue(validate.assess(report)['passes'])
        report['unmeasured_metrics_experiment']=True
        self.assertFalse(validate.assess(report)['passes'])
        report['unmeasured_metrics_experiment']=False
        saved=report.pop('performance_metrics')
        self.assertFalse(validate.assess(report)['passes'])
        report['performance_metrics']=saved
        report['phases'][0]['unavailable_responses']=1
        self.assertFalse(validate.assess(report)['passes'])
        report['phases'][0]['unavailable_responses']=0; report['phases'][0]['elapsed_seconds']=599
        self.assertFalse(validate.assess(report)['passes'])
