#!/usr/bin/env python3
"""Analyze go test -json output: no empty suite, missing packages, unexpected skips or silent failures."""
import argparse
import json
from pathlib import Path
import sys

def audit(lines,required_packages=(),allow_skips=()):
    runs={}; passed=set(); failed=set(); skipped=[]; pkg_pass=set(); errors=[]
    for lineno,line in enumerate(lines,1):
        if not line.strip(): continue
        try: e=json.loads(line)
        except ValueError:
            errors.append(f'line {lineno}: invalid JSON');continue
        pkg=e.get('Package',''); name=e.get('Test'); action=e.get('Action')
        if not pkg or not action: continue
        if name:
            key=(pkg,name)
            if action=='run': runs[key]=True
            if action=='pass': passed.add(key)
            if action=='fail': failed.add(key)
            if action=='skip': skipped.append(key)
        else:
            if action=='pass': pkg_pass.add(pkg)
            if action=='fail': errors.append(f'package failed: {pkg}')
    if not passed: errors.append('no passed test cases: empty or all-skipped test suite')
    for pkg in required_packages:
        if pkg not in pkg_pass: errors.append(f'required package not passing: {pkg}')
        if not any(p==pkg for p,n in passed): errors.append(f'required package has no passing tests: {pkg}')
    for pkg,name in skipped:
        if not any(name.startswith(prefix) for prefix in allow_skips):
            errors.append(f'unexpected test skip: {pkg}/{name}')
    for pkg,name in failed: errors.append(f'failed test: {pkg}/{name}')
    return errors,{'test_passes':len(passed),'test_skips':len(skipped),'package_passes':len(pkg_pass)}

def main():
    p=argparse.ArgumentParser()
    p.add_argument('file',type=Path)
    p.add_argument('--required-package',action='append',default=[])
    p.add_argument('--allow-skip-prefix',action='append',default=[])
    a=p.parse_args()
    errors,stats=audit(a.file.open(encoding='utf8'),a.required_package,a.allow_skip_prefix)
    print(json.dumps(stats,sort_keys=True))
    for e in errors:print('FAIL:',e,file=sys.stderr)
    return bool(errors)

if __name__=='__main__': sys.exit(main())
