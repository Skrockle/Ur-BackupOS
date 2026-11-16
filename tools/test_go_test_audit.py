import importlib.util
import json
from pathlib import Path
import unittest
p=Path(__file__).with_name('go_test_audit.py')
spec=importlib.util.spec_from_file_location('go_test_audit',p)
a=importlib.util.module_from_spec(spec)
spec.loader.exec_module(a)
P='ur-backupos/internal/jobs'
def lines(*records): return [json.dumps(x) for x in records]
class GoAudit(unittest.TestCase):
    def test_pass(self):
        ev=lines({'Package':P,'Test':'TestJob','Action':'pass'},{'Package':P,'Action':'pass'})
        self.assertEqual(a.audit(ev,[P])[0],[])
    def test_no_tests_fails(self):
        self.assertTrue(a.audit(lines({'Package':P,'Action':'pass'}),[P])[0])
    def test_skip_fails(self):
        ev=lines({'Package':P,'Test':'TestJob','Action':'skip'},{'Package':P,'Action':'pass'})
        self.assertTrue(a.audit(ev,[P])[0])
    def test_failure_cannot_be_hidden_by_pass(self):
        ev=lines({'Package':P,'Test':'TestJob','Action':'fail'},{'Package':P,'Test':'TestOther','Action':'pass'},{'Package':P,'Action':'pass'})
        self.assertTrue(a.audit(ev,[P])[0])
    def test_missing_package_fails(self):
        ev=lines({'Package':'some/other','Test':'TestOther','Action':'pass'},{'Package':'some/other','Action':'pass'})
        self.assertTrue(a.audit(ev,[P])[0])
    def test_invalid_json_fails(self):
        self.assertTrue(a.audit(['{bad'])[0])
if __name__=='__main__': unittest.main()
