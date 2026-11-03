#!/usr/bin/env python3
"""Summarize sampled local process measurements without claiming a peak."""
import argparse
from datetime import datetime
import json
from pathlib import Path


def stamp(value): return datetime.fromisoformat(value.replace('Z','+00:00'))
def cpu_seconds(value):
    days = 0
    if '-' in value:
        days, value = value.split('-',1); days = int(days)
    total = 0.0
    for part in value.split(':'): total = total * 60 + float(part)
    return total + days * 86400

def parse_ps(value):
    rows = {}
    for line in value.splitlines():
        fields=line.split()
        if len(fields)!=4: raise ValueError('invalid process sample')
        pid, cpu, rss, elapsed = fields
        rows[int(pid)]={'cpu_percent':float(cpu),'rss_kib':int(rss),'cpu_seconds':cpu_seconds(elapsed)}
    return rows

def summarize(report, metadata, samples, overhead):
    app = set(metadata['environment']['app_processes'].values())
    provider = metadata['environment']['excluded_processes']['fixture-idp']
    output = {'method':'5-second ps point samples; summed RSS may double-count shared pages and is not a continuous peak; CPU uses cumulative process time between observed samples','phases':[]}
    for phase in report['phases']:
        start,end=stamp(phase['started_at']),stamp(phase['ended_at'])
        points=[(stamp(x['at_utc']),parse_ps(x['ps'])) for x in samples if x['status']==0 and start <= stamp(x['at_utc']) <= end]
        complete=bool(points) and all(app.issubset(rows) and provider in rows for _,rows in points)
        item={'name':phase['name'],'sample_count':len(points),'all_expected_pids_present':complete,'sampling_bounds':[points[0][0].isoformat(),points[-1][0].isoformat()] if points else [], 'max_sampled_app_rss_kib':max((sum(rows[p]['rss_kib'] for p in app) for _,rows in points if app.issubset(rows)),default=None), 'max_sampled_fixture_provider_rss_kib':max((rows[provider]['rss_kib'] for _,rows in points if provider in rows),default=None)}
        if len(points)>=2 and complete and points[-1][0] > points[0][0]:
            elapsed=(points[-1][0]-points[0][0]).total_seconds()
            item['observed_app_cpu_percent'] = sum(points[-1][1][p]['cpu_seconds']-points[0][1][p]['cpu_seconds'] for p in app)/elapsed*100
            item['observed_fixture_provider_cpu_percent'] = (points[-1][1][provider]['cpu_seconds']-points[0][1][provider]['cpu_seconds'])/elapsed*100
        part=[x for x in overhead if x['ps_status']==0 and start <= stamp(x['at_utc']) <= end]
        item['partial_overhead_samples'] = len(part)
        item['max_sampled_postgres_tree_rss_kib'] = max((sum(p['rss_kib'] for p in x['postgres_tree']) for x in part),default=None)
        item['max_sampled_postgres_ps_cpu_percent_sum'] = max((sum(p['pcpu'] for p in x['postgres_tree']) for x in part),default=None)
        item['max_sampled_load_tool_ps_cpu_percent_sum'] = max((sum(p['pcpu'] for p in x['load_tool']) for x in part if x['load_tool_processes_found']==1),default=None)
        item['max_sampled_load_tool_rss_kib'] = max((sum(p['rss_kib'] for p in x['load_tool']) for x in part if x['load_tool_processes_found']==1),default=None)
        output['phases'].append(item)
    return output

def main():
    p=argparse.ArgumentParser();p.add_argument('--report',type=Path,required=True);p.add_argument('--metadata',type=Path,required=True);p.add_argument('--samples',type=Path,required=True);p.add_argument('--overhead',type=Path,required=True);p.add_argument('--output',type=Path,required=True);a=p.parse_args()
    lines=lambda path:[json.loads(line) for line in path.read_text().splitlines() if line]
    result=summarize(json.loads(a.report.read_text()),json.loads(a.metadata.read_text()),lines(a.samples),lines(a.overhead))
    with a.output.open('x') as f: json.dump(result,f,indent=2)
    print('Saved sampled process summary; inspect completeness and scope.')

if __name__=='__main__':main()
