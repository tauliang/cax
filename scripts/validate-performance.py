#!/usr/bin/env python3
"""Assess the retained fixture workload without treating omissions as success."""
import argparse
from datetime import datetime
import json
from pathlib import Path


def stamp(value): return datetime.fromisoformat(value.replace('Z','+00:00'))

def assess(report):
    checks = {}
    setup = report.get('setup', {})
    checks['fixture_and_rate'] = report.get('local_fixture_only') is True and report.get('requested_rps') == 20 and not report.get('error') and not report.get('unmeasured_metrics_experiment')
    checks['sessions'] = setup.get('requested') == setup.get('authenticated') == 200 and all(setup.get(k) == 0 for k in ('failures','warmup_failures','warmup_unavailable')) and report.get('cleanup_failures') == 0
    bundles = report.get('bundle_sessions', {})
    checks['five_bundles'] = len(bundles) == 5 and sum(bundles.values()) == 200 and all(isinstance(n, int) and n > 0 for n in bundles.values())
    phases = report.get('phases', [])
    checks['phases_present'] = len(phases) == 2
    summaries = []
    for i, phase in enumerate(phases):
        expected_name = ('warmed_cache','uncached')[i] if i < 2 else 'unexpected'
        duration = phase.get('planned_seconds', 0)
        count = int(duration * 20)
        samples = phase.get('samples', [])
        valid = phase.get('name') == expected_name and duration > 0 and phase.get('elapsed_clock') == 'monotonic' and phase.get('elapsed_seconds', 0) >= duration and count > 0 and all(phase.get(k) == count for k in ('scheduled','completed','successes')) and all(phase.get(k) == 0 for k in ('failures','dropped','unavailable_responses')) and len(samples) == count
        try:
            start = datetime.fromisoformat(phase['started_at'].replace('Z','+00:00'))
            end = datetime.fromisoformat(phase['ended_at'].replace('Z','+00:00'))
            drained = datetime.fromisoformat(phase['drained_at'].replace('Z','+00:00'))
            valid = valid and end > start and drained >= end
        except (KeyError, ValueError, TypeError): valid = False
        body_values = [s.get('response_body_bytes') for s in samples]
        valid = valid and all(isinstance(v, int) and v > 0 for v in body_values)
        summaries.append({'name':phase.get('name'), 'valid':valid, 'scheduled':phase.get('scheduled'), 'completed':phase.get('completed'), 'dropped':phase.get('dropped'), 'failures':phase.get('failures'), 'unavailable':phase.get('unavailable_responses'), 'elapsed_seconds':phase.get('elapsed_seconds'), 'p95_ms':phase.get('p95_ms'), 'decoded_response_body_bytes':sum(v for v in body_values if isinstance(v, int))})
    metrics = report.get('performance_metrics', [])
    counter_names = ('cache_hits','cache_misses','fetch_executions','agency_http_attempts')
    metric_summaries = []
    metrics_valid = len(metrics) == 2 and len(phases) == 2
    for i, window in enumerate(metrics):
        try:
            phase=phases[i]; before=window['before']; after=window['after']; old=before['services']; new=after['services']
            valid=window['name']==phase['name'] and len(old)==4 and set(old)==set(new) and stamp(before['at']) <= stamp(phase['started_at']) and stamp(after['at']) >= stamp(phase['drained_at'])
            delta={}
            for service in old:
                valid = valid and set(old[service]) == set(counter_names) and set(new[service]) == set(counter_names)
                values={key:new[service][key]-old[service][key] for key in counter_names}
                valid = valid and all(isinstance(old[service][key],int) and isinstance(new[service][key],int) and old[service][key]>=0 and values[key]>=0 for key in counter_names)
                valid = valid and values['agency_http_attempts'] <= values['fetch_executions'] <= values['cache_misses']
                if i == 0: valid = valid and all(values[key]>0 for key in counter_names)
                delta[service]=values
            metric_summaries.append({'name':window['name'],'valid':bool(valid),'deltas':delta})
            metrics_valid=metrics_valid and bool(valid)
        except (IndexError,KeyError,TypeError,ValueError): metrics_valid=False
    checks['measured_counters'] = metrics_valid and len(metric_summaries)==2
    checks['all_phases'] = len(summaries) == 2 and all(x['valid'] for x in summaries)
    checks['ten_minute_warm'] = len(phases) > 0 and phases[0].get('planned_seconds', 0) >= 600
    checks['warm_p95_budget'] = len(phases) > 0 and isinstance(phases[0].get('p95_ms'), (int,float)) and 0 < phases[0]['p95_ms'] <= 300
    return {'passes': all(checks.values()), 'checks':checks, 'phases':summaries, 'counter_windows':metric_summaries, 'scope':'local synthetic sessions; decoded response-body bytes only; app RSS and asset budgets assessed separately'}


def main():
    parser=argparse.ArgumentParser(); parser.add_argument('--report', type=Path, required=True); parser.add_argument('--output', type=Path, required=True); args=parser.parse_args()
    result=assess(json.loads(args.report.read_text()))
    with args.output.open('x') as f: json.dump(result, f, indent=2)
    print('Workload assessment:', 'PASS' if result['passes'] else 'INCOMPLETE OR BUDGET FAILED')
    if not result['passes']: raise SystemExit(1)

if __name__=='__main__': main()
