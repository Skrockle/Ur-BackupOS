import importlib.util
from pathlib import Path
import unittest
p=Path(__file__).with_name('go_mutation_probe.py')
spec=importlib.util.spec_from_file_location('go_mutation_probe',p)
a=importlib.util.module_from_spec(spec)
spec.loader.exec_module(a)
class Mutator(unittest.TestCase):
    def test_targeted_mutation(self):
        s='func f() {\n if !valid {\n return err\n }\n}'
        self.assertIn('if false {',a.mutate(s))
    def test_no_target_fails(self):
        with self.assertRaises(ValueError): a.mutate('func f() {}')
    def test_ambiguous_target_fails(self):
        with self.assertRaises(ValueError): a.mutate('if !valid {\nif !valid {')
if __name__=='__main__':unittest.main()
