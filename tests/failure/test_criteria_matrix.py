import importlib.util
import json
import unittest
from pathlib import Path

path = Path(__file__).resolve().parents[2] / 'scripts/criteria-matrix.py'
spec = importlib.util.spec_from_file_location('criteria_matrix', path)
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)

class CriterionMetadataValidation(unittest.TestCase):
    def test_enrichment_status_rejects_ledger_source_drift(self):
        rows = [
            {'criterion_id': 'E9.3.LG02', 'status': 'Verified; paired evidence accepted'},
            {'criterion_id': 'E10.2.LG02', 'status': 'Partial: fixture evidence'},
        ]
        verified = '- [x] **E9.3.LG02** — Recorded.'
        partial = '- [ ] **E10.2.LG02** — One-account evidence.'
        module.validate_enrichment_status(rows, '\n'.join((verified, partial)))
        for lines in ((verified,), (verified, partial, partial), (verified, partial.replace('[ ]', '[x]')),
                      (verified.replace('[x]', '[ ]'), partial), (verified, partial.replace('LG02', 'LG99'))):
            with self.subTest(lines=lines), self.assertRaises(ValueError):
                module.validate_enrichment_status(rows, '\n'.join(lines))

    def test_mvp_inventory_rejects_removed_duplicate_or_changed_gate(self):
        gates = json.loads(module.MVP.read_text())
        module.validate_gate_inventory(gates)
        for altered in (gates[:-1], gates + gates[:1], [dict(gates[0], status='wrong')] + gates[1:]):
            with self.subTest(length=len(altered)), self.assertRaises(ValueError):
                module.validate_gate_inventory(altered)

    def test_rejects_missing_metadata_and_duplicate_or_unknown_criterion(self):
        rows = [{'criterion_id': 'E9.1.AC01'}]
        item = {'criterion_id': 'E9.1.AC01', 'implementation': ['README.md'], 'test': ['README.md'], 'evidence': 'README.md', 'story_report': 'README.md', 'date': '2026-10-31', 'environment': 'local', 'provider': 'fixture', 'scope': 'synthetic', 'mvp_gates': [{'gate_id':'#10.AC01','relation':'same boundary','type':'same_boundary'}], 'mvp_relation':'same boundary', 'result_refs':['r1']}
        module.validate_metadata(rows, [item], {'#10.AC01'}, {'r1'})
        for metadata in ([], [item, item], [dict(item, criterion_id='E9.1.AC02')], [dict(item, implementation=[])], [dict(item, test=[])], [dict(item, date='')], [dict(item, date='not a date')], [dict(item, test=['../outside'])], [dict(item, provider='')], [dict(item, mvp_gates=[{'gate_id':'#999.AC01','relation':'bad','type':'same_boundary'}])], [dict(item, mvp_gates=[{'gate_id':'#10.AC01','relation':'same','type':'same_boundary'}, {'gate_id':'#10.AC01','relation':'duplicate','type':'same_boundary'}])], [dict(item, mvp_gates=[], mvp_relation='')], [dict(item, result_refs=['unknown'])], [dict(item, evidence='does-not-exist')]):
            with self.subTest(metadata=metadata), self.assertRaises(ValueError):
                module.validate_metadata(rows, metadata, {'#10.AC01'}, {'r1'})

if __name__ == '__main__': unittest.main()

class ProvenanceAndDispositionValidation(unittest.TestCase):
    def test_rejects_missing_or_unknown_result_and_missing_disposition(self):
        valid = {'result_id':'r1','date':'2026-10-31','environment':'local','provider':'fixture','source_revision':'record-only','scope':'synthetic','evidence':['README.md']}
        module.validate_results([valid])
        for results in ([], [valid, valid], [dict(valid, environment='')], [dict(valid, evidence=['missing-file'])]):
            with self.subTest(results=results), self.assertRaises(ValueError):
                module.validate_results(results)
        gate = {'gate_id':'#10.AC01','disposition':'open','applicability':'applicable','implementation':['README.md'],'test':['README.md'],'results':['r1']}
        module.validate_gate_dispositions([gate], {'r1'})
        for gates in ([dict(gate, disposition='')], [dict(gate, applicability='')], [dict(gate, applicability='unreviewed')], [dict(gate, results=['unknown'])], [dict(gate, test=[])], [dict(gate, gate_id='#bad')]):
            with self.subTest(gates=gates), self.assertRaises(ValueError):
                module.validate_gate_dispositions(gates, {'r1'})
