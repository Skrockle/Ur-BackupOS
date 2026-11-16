#!/usr/bin/env python3
"""Fail-closed static/semantic audit of the AP35 qualification harness.
This is a guard *on the tests*, not a substitute for integration testing.
"""
import argparse
import ast
import json
from pathlib import Path
import sys

SCRIPT = Path('scripts/qual-s3-compliance-retention.py')
EVIDENCE = Path('docs/development/evidence/2026-11-16-s3-compliance-retention.json')


def _source(node):
    return ast.unparse(node)


def check_script(source):
    errors = []
    try:
        tree = ast.parse(source)
    except SyntaxError as exc:
        return [f'qualification script syntax invalid: {exc}']
    funcs = {n.name: n for n in tree.body if isinstance(n, (ast.FunctionDef, ast.AsyncFunctionDef))}
    if 'main' not in funcs:
        return ['qualification script has no main()']
    main = funcs['main']
    body = _source(main)
    steps = [n for n in ast.walk(main) if isinstance(n, ast.Call) and isinstance(n.func, ast.Name) and n.func.id == 'step']
    # These are the invariants broken by the independent #35 review.
    if 'days == str(RETENTION_DAYS)' not in body:
        errors.append('AP35: returned S3 Days must be asserted against RETENTION_DAYS')
    if 'mode == \'COMPLIANCE\'' not in body:
        errors.append('AP35: returned S3 mode must be asserted COMPLIANCE')
    # Distinguish PUT status from the following GET; a GET=200 may never mask PUT=500.
    if 'st_put' not in body or 'if st_put == 200:' not in body:
        errors.append('AP35: keep PUT retention status distinct from subsequent GET status')
    if 'until != until_before' not in body or 'until == until_before' not in body:
        errors.append('AP35: retention extension needs before/after assertions for accepted and denied writes')
    if not any('SHORTENING' in _source(n) for n in ast.walk(main) if isinstance(n, ast.Call) and isinstance(n.func, ast.Name) and n.func.id == 'expect'):
        errors.append('AP35: missing shortening rejection assertion')
    if not any('versioning suspend' in _source(n).lower() for n in ast.walk(main) if isinstance(n, ast.Call) and isinstance(n.func, ast.Name) and n.func.id == 'expect'):
        errors.append('AP35: missing versioning suspension rejection assertion')
    # Require S3 DeleteObjects canonical bucket-level ?delete request; not object-level.
    candidates=[]
    for n in ast.walk(main):
        if isinstance(n, ast.Call) and isinstance(n.func, ast.Name) and n.func.id == 's3':
            if any('delete' in _source(k).lower() for k in n.keywords if k.arg == 'query'):
                candidates.append(n)
    canonical = any(len(n.args)>=2 and _source(n.args[0]) == "'POST'" and _source(n.args[1]) == "f'/{BUCKET}'" for n in candidates)
    if not canonical:
        errors.append('AP35: missing canonical POST /{bucket}?delete probe')
    if len(steps) < 25:
        errors.append(f'AP35: unexpectedly few qualification step() sites ({len(steps)})')
    return errors


def step_count(source):
    tree=ast.parse(source)
    main=next(n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name=='main')
    return sum(isinstance(n, ast.Call) and isinstance(n.func, ast.Name) and n.func.id=='step' for n in ast.walk(main))


def check_evidence(source, evidence):
    errors=[]
    if not isinstance(evidence, dict):
        return ['AP35 evidence must be an object']
    count=step_count(source)
    declared=evidence.get('runtime_steps_passed')
    if declared != count:
        errors.append(f'AP35: evidence runtime_steps_passed={declared}, script has {count} static step() calls; reconcile counts and branch-dependent steps')
    days=evidence.get('retention_days')
    if days != 1:
        errors.append(f'AP35: qualified 24-hour beta default must be 1 S3 day (recorded={days!r})')
    steps=evidence.get('steps')
    if not isinstance(steps,list) or not steps:
        errors.append('AP35: missing step evidence')
    elif any(not isinstance(x,dict) for x in steps):
        errors.append('AP35: malformed step evidence')
    return errors


def check(path, evidence_path=None):
    if not path.is_file():
        return [f'missing qualification script: {path}']
    source=path.read_text(encoding='utf-8')
    errors=check_script(source)
    if evidence_path is not None:
        if not evidence_path.is_file():
            errors.append(f'missing evidence: {evidence_path}')
        elif not errors:
            try:
                errors += check_evidence(source,json.loads(evidence_path.read_text(encoding='utf-8')))
            except (ValueError,SyntaxError) as exc:
                errors.append(f'cannot parse evidence/script: {exc}')
    return errors


def main():
    p=argparse.ArgumentParser()
    p.add_argument('--script',type=Path,default=SCRIPT)
    p.add_argument('--evidence',type=Path,default=None,help='Optional existing evidence consistency check; required in separate evidence gate')
    a=p.parse_args()
    errors=check(a.script,a.evidence)
    for error in errors:
        print('FAIL:',error,file=sys.stderr)
    if errors:
        return 1
    print('AP35 assurance rules satisfied; NOT a backend integration qualification')
    return 0

if __name__=='__main__':
    sys.exit(main())
