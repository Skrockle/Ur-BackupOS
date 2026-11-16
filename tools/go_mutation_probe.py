#!/usr/bin/env python3
"""Run one intentional *production-code* mutation in disposable Git worktree.
A surviving mutant FAILS the gate. This never touches the real working tree.
"""
import argparse
from pathlib import Path
import subprocess
import sys
import tempfile

TARGET = Path('internal/state/configuration.go')
OLD = 'if !valid {'
NEW = 'if false { // MUTATION: metadata validation disabled'
TEST = ['go','test','-count=1','-timeout=8m','./internal/state']


def mutate(s):
    hits=s.count(OLD)
    if hits != 1:
        raise ValueError(f'mutation target ambiguous/missing: expected once, found {hits}')
    return s.replace(OLD,NEW,1)


def run(cmd,cwd=None):
    return subprocess.run(cmd,cwd=cwd,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True,timeout=600,check=False)


def main():
    parser=argparse.ArgumentParser()
    parser.add_argument('--repo',type=Path,default=Path('.'))
    args=parser.parse_args()
    repo=args.repo.resolve()
    if not (repo/'.git').exists():
        print('Must run from a Git checkout',file=sys.stderr);return 2
    # Baseline must be green. Never interpret an already failing test as mutation effectiveness.
    baseline=run(TEST,cwd=repo)
    if baseline.returncode:
        print('FAIL: baseline tests are red before mutation',file=sys.stderr)
        print(baseline.stdout[-5000:]);return 1
    with tempfile.TemporaryDirectory(prefix='ubos-mutant-') as temp:
        scratch=Path(temp)/'repo'
        added=False
        try:
            setup=run(['git','worktree','add','--detach',str(scratch),'HEAD'],cwd=repo)
            if setup.returncode:
                print('FAIL: cannot create isolated worktree',setup.stdout[-1000:]);return 2
            added=True
            target=scratch/TARGET
            target.write_text(mutate(target.read_text(encoding='utf-8')),encoding='utf-8')
            result=run(TEST,cwd=scratch)
            if result.returncode==0:
                print('FAIL: MUTANT SURVIVED — validation disabled but state tests stayed green')
                return 1
            print('PASS: state tests killed the invalid-metadata-validation mutant')
            return 0
        except (ValueError,OSError,subprocess.TimeoutExpired) as exc:
            print(f'FAIL: mutation probe incomplete: {exc}',file=sys.stderr);return 2
        finally:
            if added:
                cleanup=run(['git','worktree','remove','--force',str(scratch)],cwd=repo)
                if cleanup.returncode:
                    print('WARNING: worktree cleanup requires inspection',file=sys.stderr)

if __name__=='__main__':sys.exit(main())
