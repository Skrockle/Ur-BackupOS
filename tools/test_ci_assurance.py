"""Mutation/negative controls. Corruptions must be detected by the assurance gate."""
import importlib.util
from pathlib import Path
import unittest

p=Path(__file__).with_name('ci_assurance.py')
spec=importlib.util.spec_from_file_location('ci_assurance',p)
a=importlib.util.module_from_spec(spec)
spec.loader.exec_module(a)

# Deliberately simple synthetic fixture; protects the auditor from false-positive success.
F='''
def main():
    def step(x): pass
    def expect(x, msg): pass
    mode = 'COMPLIANCE'
    days = '1'
    expect(mode == 'COMPLIANCE', 'mode')
    expect(days == str(RETENTION_DAYS), 'days')
    st_put = 200
    until_before = 't1'
    until = 't2'
    if st_put == 200:
        expect(until != until_before, 'extension')
    else:
        expect(until == until_before, 'denied')
    expect(st == 403, 'SHORTENING denied')
    expect(st == 409, 'versioning suspend denied')
    s3('POST', f'/{BUCKET}', query=[('delete','')])
''' + '\n'.join(f'    step("test-{i}")' for i in range(26))

class MutationControls(unittest.TestCase):
    def test_valid_fixture_passes(self):
        self.assertEqual(a.check_script(F),[])
    def test_missing_days_assertion_is_rejected(self):
        self.assertTrue(a.check_script(F.replace('days == str(RETENTION_DAYS)','True')))
    def test_get_success_must_not_mask_put_failure(self):
        self.assertTrue(a.check_script(F.replace('if st_put == 200:', 'if st == 200:')))
    def test_extension_change_must_be_asserted(self):
        self.assertTrue(a.check_script(F.replace('until != until_before','bool(until)')))
    def test_wrong_bulk_delete_endpoint_rejected(self):
        self.assertTrue(a.check_script(F.replace("f'/{BUCKET}', query=[('delete','')]", "f'/{BUCKET}/data/file', query=[('delete','')]")))
    def test_missing_protection_rejected(self):
        self.assertTrue(a.check_script(F.replace("expect(st == 403, 'SHORTENING denied')", "pass")))
    def test_evidence_count_mismatch_rejected(self):
        ev={'runtime_steps_passed':25,'retention_days':1,'steps':[{'step':'s','result':'pass'}]}
        self.assertTrue(any('runtime_steps_passed' in x for x in a.check_evidence(F,ev)))
    def test_wrong_retention_days_rejected(self):
        ev={'runtime_steps_passed':26,'retention_days':24,'steps':[{'step':'s','result':'pass'}]}
        self.assertTrue(any('24-hour' in x for x in a.check_evidence(F,ev)))

if __name__=='__main__':
    unittest.main()
