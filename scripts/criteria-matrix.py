#!/usr/bin/env python3
"""Validate and render criterion evidence and the unchanged MVP gate crosswalk."""
import argparse
import csv
import io
import json
import re
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / 'docs/superpowers/plans/2026-10-31-demo-v2-requirements.csv'
LEDGER = ROOT / 'docs/enrichment-acceptance.md'
OUTPUT = ROOT / 'docs/evidence/enrichment/criterion-matrix.csv'
METADATA = ROOT / 'docs/evidence/enrichment/criterion-metadata.json'
MVP = ROOT / 'docs/evidence/enrichment/mvp-gates.json'
MVP_OUTPUT = ROOT / 'docs/evidence/enrichment/mvp-gates.csv'
RESULTS = ROOT / 'docs/evidence/enrichment/result-contexts.json'
DISPOSITIONS = ROOT / 'docs/evidence/enrichment/mvp-dispositions.json'
COMMITS = {'E9.1':'f70373c','E9.2':'6988a9f','E9.3':'e5349d6','E10.1':'2224a38','E10.2':'0dda4e1','E10.3':'ba686ba','E11.1':'097ed99','E11.2':'24a9346','E11.3':'aeb617e','E12.1':'a922480','E12.2':'147ffd5','E12.3':'8e53860','E13.1':'07c073c','E13.2':'c494531','E13.3':'commit containing this matrix (base c494531)'}
MVP_ISSUES = {'#10':'E1.1','#12':'E1.3','#13':'E2.1','#14':'E2.2','#31':'E6.4','#32':'E7.1','#33':'E7.2','#34':'E7.3','#35':'E8.1','#36':'E8.2','#37':'E8.3'}
FIELDS = ['criterion_id','story','criterion','planned_verification','result','implementation_commit','implementation_refs','related_test_refs','evidence','story_report','result_contexts','mvp_crosswalk','mvp_relation']


def check_ref(ref):
    path, sep, symbol = ref.partition('::')
    target = ROOT / path
    if not path or target.is_absolute() and not target.is_relative_to(ROOT) or '..' in Path(path).parts or not target.exists() or (sep and (not target.is_file() or not symbol or symbol not in target.read_text())):
        raise ValueError('missing reference: ' + ref)


def validate_enrichment_status(rows, ledger):
    entries = re.findall(r'^- \[([ x])\] \*\*(E\d+\.\d+\.(?:AC|LG)\d+)\*\*', ledger, re.MULTILINE)
    checked = {criterion: mark == 'x' for mark, criterion in entries}
    if len(entries) != len(checked) or set(checked) != {row['criterion_id'] for row in rows}:
        raise ValueError('enrichment ledger is missing criteria or contains duplicate or unknown criteria')
    for row in rows:
        status = re.match(r'^(Verified|Open|Partial)\b', row['status'])
        if not status or checked[row['criterion_id']] != (status[1] == 'Verified'):
            raise ValueError('enrichment ledger status differs from source: ' + row['criterion_id'])


def validate_metadata(rows, metadata, known_gates, result_ids):
    ids = [r['criterion_id'] for r in rows]
    mapped = [m.get('criterion_id') for m in metadata]
    if len(ids) != len(set(ids)) or len(mapped) != len(set(mapped)) or set(ids) != set(mapped):
        raise ValueError('missing, duplicate or unknown criterion metadata')
    for m in metadata:
        for key in ('date', 'environment', 'provider', 'scope', 'evidence', 'story_report'):
            if not isinstance(m.get(key), str) or not m[key].strip():
                raise ValueError('missing context: ' + key)
        if not re.match(r'^2026-\d{2}-\d{2}', m['date']):
            raise ValueError('invalid evidence date')
        for key in ('implementation', 'test', 'result_refs'):
            values = m.get(key)
            if not isinstance(values, list) or not values or len(values) != len(set(values)):
                raise ValueError('missing or duplicate references: ' + key)
        if not set(m['result_refs']) <= result_ids:
            raise ValueError('unknown result context')
        relations = m.get('mvp_gates')
        if not isinstance(relations, list) or not isinstance(m.get('mvp_relation'), str) or not m['mvp_relation'].strip():
            raise ValueError('missing crosswalk disposition')
        ids = [x.get('gate_id') for x in relations]
        if len(ids) != len(set(ids)) or not set(ids) <= known_gates or any(not x.get('relation') or x.get('type') not in {'same_boundary','prerequisite','supplementary_fixture','pending_human','roadmap'} for x in relations):
            raise ValueError('unknown, duplicate or unqualified MVP crosswalk')
        for ref in m['implementation'] + m['test'] + [m['evidence'], m['story_report']]:
            check_ref(ref)


def validate_results(results):
    ids = [r.get('result_id') for r in results]
    if not ids or len(ids) != len(set(ids)) or any(not x for x in ids):
        raise ValueError('missing or duplicate result contexts')
    for r in results:
        for key in ('date', 'environment', 'provider', 'source_revision', 'scope'):
            if not isinstance(r.get(key), str) or not r[key].strip():
                raise ValueError('missing result context: ' + key)
        if r['date'] != 'NOT RUN' and not re.match(r'^2026-\d{2}-\d{2}', r['date']):
            raise ValueError('invalid result date')
        if not isinstance(r.get('evidence'), list) or not r['evidence']:
            raise ValueError('missing result evidence')
        for ref in r['evidence']: check_ref(ref)


def validate_gate_dispositions(dispositions, result_ids):
    ids = [d.get('gate_id') for d in dispositions]
    if not ids or len(ids) != len(set(ids)):
        raise ValueError('missing or duplicate gate dispositions')
    for d in dispositions:
        if not re.fullmatch(r'#(?:10|12|13|14|31|32|33|34|35|36|37)\.(?:AC|LG)\d{2}|#39\.ROADMAP', d.get('gate_id','')):
            raise ValueError('unknown gate id')
        if d.get('applicability') not in {'applicable', 'roadmap_reference'} or not d.get('disposition'):
            raise ValueError('missing or unknown gate disposition')
        if (d['gate_id'] == '#39.ROADMAP') != (d['applicability'] == 'roadmap_reference'):
            raise ValueError('invalid roadmap applicability')
        for key in ('implementation', 'test', 'results'):
            if not isinstance(d.get(key), list) or not d[key] or len(d[key]) != len(set(d[key])):
                raise ValueError('missing or duplicate gate references')
        if not set(d['results']) <= result_ids: raise ValueError('unknown gate result')
        for ref in d['implementation'] + d['test']: check_ref(ref)


def validate_gate_inventory(gates):
    expected = []
    for issue, story in MVP_ISSUES.items():
        path = 'docs/stories/' + story + '.md'
        section = (ROOT / path).read_text().split('## Acceptance criteria', 1)[1].split('## Implementation evidence', 1)[0]
        kind, number = 'AC', 0
        for line in section.splitlines():
            if line.startswith('### Login.gov'):
                kind, number = 'LG', 0
            match = re.fullmatch(r'- \[([ x])\] (.*)', line)
            if match:
                number += 1
                expected.append({'gate_id': f'{issue}.{kind}{number:02}', 'issue': issue, 'story': story,
                                 'criterion': match.group(2), 'status': 'checked' if match.group(1) == 'x' else 'open', 'source': path})
    expected.append({'gate_id':'#39.ROADMAP', 'issue':'#39', 'story':'ROADMAP', 'criterion':'Roadmap and release gates remain under their original ownership.', 'status':'see source', 'source':'docs/roadmap.md'})
    if gates != expected:
        raise ValueError('MVP inventory missing, duplicated, unknown or different from source')
    for gate in gates:
        check_ref(gate['source'])


def csv_text(fields, rows):
    out = io.StringIO(newline='')
    writer = csv.DictWriter(out, fieldnames=fields, lineterminator='\n')
    writer.writeheader(); writer.writerows(rows)
    return out.getvalue()


def render():
    with SOURCE.open(newline='') as f: rows = list(csv.DictReader(f))
    if len(rows) != 169 or set(r['story'] for r in rows) != set(COMMITS):
        raise ValueError('source criteria are incomplete')
    validate_enrichment_status(rows, LEDGER.read_text())
    metadata = json.loads(METADATA.read_text())
    gates = json.loads(MVP.read_text())
    validate_gate_inventory(gates)
    issues = {g['gate_id'] for g in gates}
    results = json.loads(RESULTS.read_text())
    dispositions = json.loads(DISPOSITIONS.read_text())
    validate_results(results)
    result_ids = {r['result_id'] for r in results}
    validate_gate_dispositions(dispositions, result_ids)
    if {d['gate_id'] for d in dispositions} != issues:
        raise ValueError('missing or unknown baseline gate disposition')
    source_status = {g['gate_id']:g['status'] for g in gates}
    for d in dispositions:
        if source_status[d['gate_id']] == 'open' and 'NOT RUN' not in d['disposition']:
            raise ValueError('open baseline gate must retain its unresolved disposition')
    validate_metadata(rows, metadata, issues, result_ids)
    result_by_id = {r['result_id']: r for r in results}
    disposition_by_id = {d['gate_id']: d for d in dispositions}
    by_id = {m['criterion_id']:m for m in metadata}
    result=[]
    for r in rows:
        m=by_id[r['criterion_id']]
        result.append({'criterion_id':r['criterion_id'],'story':r['story'],'criterion':r['criterion'],'planned_verification':r['planned_verification'],'result':r['status'],'implementation_commit':COMMITS[r['story']],'implementation_refs':'; '.join(m['implementation']),'related_test_refs':'; '.join(m['test']),'evidence':m['evidence'],'story_report':m['story_report'],'result_contexts':json.dumps([result_by_id[x] for x in m['result_refs']],ensure_ascii=False,separators=(',',':')),'mvp_crosswalk':json.dumps(m['mvp_gates'],ensure_ascii=False,separators=(',',':')),'mvp_relation':m['mvp_relation']})
    enriched_gates=[]
    for g in gates:
        d=disposition_by_id[g['gate_id']]
        enriched_gates.append({**g, 'applicability':d['applicability'],'disposition':d['disposition'],'implementation_refs':'; '.join(d['implementation']),'test_refs':'; '.join(d['test']),'result_contexts':json.dumps([result_by_id[x] for x in d['results']],ensure_ascii=False,separators=(',',':'))})
    return csv_text(FIELDS,result), csv_text(['gate_id','issue','story','criterion','status','source','applicability','disposition','implementation_refs','test_refs','result_contexts'],enriched_gates)


def main():
    parser=argparse.ArgumentParser();parser.add_argument('--write',action='store_true');args=parser.parse_args()
    matrix,gates=render()
    if args.write: OUTPUT.write_text(matrix);MVP_OUTPUT.write_text(gates)
    elif not OUTPUT.is_file() or OUTPUT.read_text()!=matrix or not MVP_OUTPUT.is_file() or MVP_OUTPUT.read_text()!=gates:
        raise SystemExit('criterion matrix or MVP crosswalk is stale; run with --write')
    print('169 unique criteria and MVP gates mapped to scoped evidence.')
if __name__=='__main__':main()
