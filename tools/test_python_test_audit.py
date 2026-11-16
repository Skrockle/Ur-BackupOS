from pathlib import Path
import importlib.util
import unittest
p=Path(__file__).with_name('python_test_audit.py')
spec=importlib.util.spec_from_file_location('python_test_audit',p)
a=importlib.util.module_from_spec(spec)
spec.loader.exec_module(a)
class PythonAudit(unittest.TestCase):
    def test_empty_is_rejected(self):
        r=unittest.TestResult();self.assertTrue(a.inspect(None,r))
    def test_pass(self):
        r=unittest.TestResult();r.testsRun=1;self.assertFalse(a.inspect(None,r))
    def test_skip_rejected(self):
        r=unittest.TestResult();r.testsRun=1;r.skipped=[('SomeTest','opt-in')];self.assertTrue(a.inspect(None,r))
if __name__=='__main__':unittest.main()
