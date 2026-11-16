#!/usr/bin/env python3
"""Run unittest discovery with mandatory nonzero test count and no unexpected skips."""
import argparse
import sys
import unittest


def inspect(suite, result):
    errors=[]
    if result.testsRun == 0:
        errors.append('zero Python tests discovered')
    if result.skipped:
        errors.extend(f'unexpected Python skip: {name}: {reason}' for name,reason in result.skipped)
    if not result.wasSuccessful():
        errors.append('Python unit test failures/errors')
    return errors


def main():
    ap=argparse.ArgumentParser()
    ap.add_argument('--start',required=True)
    ap.add_argument('--pattern',required=True)
    opts=ap.parse_args()
    suite=unittest.defaultTestLoader.discover(opts.start,pattern=opts.pattern)
    result=unittest.TextTestRunner(verbosity=2).run(suite)
    errors=inspect(suite,result)
    for error in errors: print('FAIL:',error,file=sys.stderr)
    return int(bool(errors))

if __name__=='__main__':sys.exit(main())
