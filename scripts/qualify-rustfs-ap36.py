#!/usr/bin/env python3
"""Validate AP36 replacement evidence; the isolated VM driver can produce it."""
import argparse
import contextlib as c
import hashlib
import importlib.util
import itertools
import json
import os
from pathlib import Path as P
import re
import secrets
import shutil
import signal
import socket
import ssl
import stat
import subprocess as s
import sys
import tempfile
import time

from rustfs_pin import manifest

LAB = P('/opt/ubos-lab')
RESTIC = LAB/'bin/restic-ubos.1'
RESTIC_DIGEST = '0196ad084c189da99b47cc6dfab3a738d5196949864034851faa86d0b233800e'

METADATA = ("config/iam/format.json", "buckets/pr79-heal/.metadata.bin")


def require(condition, message):
    if not condition:
        raise ValueError(message)


def validate_matrix(rows, digest):
    require(isinstance(digest, str) and re.fullmatch(r"[0-9a-f]{64}", digest), "invalid artifact digest")
    pairs = list(itertools.combinations(range(8), 2))
    seen, snapshots = set(), set()
    for row in rows:
        pair = tuple(row["pair"])
        require(pair in pairs and all(type(i) is int for i in pair) and pair not in seen, "duplicate or unexpected pair")
        seen.add(pair)
        require(row["artifact"] == digest, "wrong artifact for pair")
        require(row["complete"] is True and row["checked_restore"] is True and row["states"] == ["completed"],
                "pair does not have a completed heal and checked restore")
        for phase, expected, width in (("before", True, 8), ("empty", False, 2), ("after", True, 2)):
            values = row[phase]
            require(set(values) == set(METADATA) and all(isinstance(v, list) and len(v) == width
                    and all(x is expected for x in v) for v in values.values()), f"missing or invalid IAM/bucket metadata in {phase}")
        snapshot = row["snapshot"]
        require(isinstance(snapshot, str) and re.fullmatch(r"[0-9a-f]{64}", snapshot)
                and snapshot not in snapshots, "invalid or reused snapshot")
        snapshots.add(snapshot)
    require(seen == set(pairs), "pair matrix incomplete")
    return sorted(rows, key=lambda row: row["pair"])


def trusted(path):
    path = P(path)
    require(path.is_absolute() and path.is_relative_to(LAB) and path.resolve(strict=True) == path,
            f"path outside or symlink under the lab root: {path}")
    for part in (path, *[x for x in path.parents if x.is_relative_to(LAB)]):
        info = part.stat()
        require(info.st_uid == 0 and info.st_mode & 0o022 == 0, f"untrusted lab path: {part}")
    return path


def verify_binary(path, pin_path):
    path = trusted(path)
    pin = manifest(trusted(pin_path))
    require(path.is_file() and os.access(path, os.X_OK) and path.stat().st_size == pin['binary_bytes'],
            "binary type, permission or size does not match the pin")
    with path.open('rb') as f:
        actual = hashlib.file_digest(f, 'sha256').hexdigest()
    require(actual == pin['binary_sha256'], "binary digest does not match the pin")
    return actual


def run(*args, **kwargs):
    return s.run(args, check=True, timeout=35, **kwargs)


def out(*args):
    return run(*args, capture_output=True, text=True).stdout.strip()


def remove_fixture(path, root, device):
    require(path.parent == root and re.fullmatch(r'(orig|new)-pr79\.[a-z0-9_]+', path.name)
            and path.resolve(strict=True) == path and path.stat().st_dev == device and root.stat().st_dev == device
            and out('findmnt', '-rn', '-M', root, '-o', 'FSTYPE') == 'xfs', "refusing cleanup outside the owned fixture")
    shutil.rmtree(path)


def qualify(w, rust, digest, mode, pair, baseline, baseline_digest):
    with socket.socket() as check:
        require(check.connect_ex(('127.0.0.1', 19680)) != 0, "test port is in use")
    print('Evidence:', w, flush=True)
    tls = w / 'tls'
    tls.mkdir()
    cert, key, pw = tls / 'rustfs_cert.pem', tls / 'rustfs_key.pem', w / 'pw'
    roots, slots = [], []
    creds = dict(RUSTFS_ACCESS_KEY='ap36' + secrets.token_hex(12), RUSTFS_SECRET_KEY=secrets.token_hex(24))
    basic = dict(PATH=os.environ['PATH'], HOME=str(w))
    env = dict(basic, **creds, RUSTFS_TLS_PATH=str(tls), RUSTFS_CONSOLE_ENABLE='false',
               RUSTFS_STORAGE_CLASS_STANDARD='EC:2', RUSTFS_ERASURE_SET_DRIVE_COUNT='4' if mode == 'full-pool' else '8')
    renv = dict(basic, AWS_ACCESS_KEY_ID=creds['RUSTFS_ACCESS_KEY'],
                AWS_SECRET_ACCESS_KEY=creds['RUSTFS_SECRET_KEY'], RESTIC_PASSWORD_FILE=str(pw))
    addr = '127.0.0.1:19680'
    helper = trusted(LAB/'rustfs/sigv4.py')
    spec = importlib.util.spec_from_file_location('ap36_sigv4', helper)
    sigv4 = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(sigv4)
    sigv4.ssl_ctx = lambda: ssl.create_default_context(cafile=str(cert))


    def api(route, method='GET'):
        code, body = sigv4.request(method, route, creds=creds, host=addr, tls=True)
        assert code == 200, code
        return json.loads(body)


    def r(*args, **kwargs):
        return run(RESTIC, '--cacert', cert, '-r', f's3:https://{addr}/pr79-heal/restic', *args, env=renv, **kwargs)


    @c.contextmanager
    def engine(label, volumes=None, executable=rust):
        with (w / (label + '.log')).open('w') as log:
            proc = s.Popen([executable, 'server', '--address', addr, *(volumes or slots)], cwd=w, env=env, stdout=log, stderr=log)
            try:
                for _ in range(90):
                    assert proc.poll() is None, (label, proc.returncode)
                    if s.run(['curl', '--noproxy', '*', '--cacert', cert, '-fsS', '--max-time', '1',
                              f'https://{addr}/health/ready'], stdout=s.DEVNULL, stderr=s.DEVNULL).returncode == 0:
                        break
                    time.sleep(.2)
                else:
                    raise RuntimeError('readiness timeout: ' + label)
                assert P(f'/proc/{proc.pid}/exe').resolve() == executable
                yield
            finally:
                if proc.poll() is None:
                    proc.terminate()
                try:
                    proc.wait(8)
                except s.TimeoutExpired:
                    proc.kill()
                    proc.wait(4)


    def unmount(p):
        if s.run(['findmnt', '-rn', '-M', p], stdout=s.DEVNULL).returncode == 0:
            for _ in range(12):
                if s.run(['umount', p], stderr=s.DEVNULL).returncode == 0:
                    return
                time.sleep(.25)
            raise RuntimeError(f'mount still busy: {p}')


    meta = METADATA


    def shards(indices):
        def populated(path):
            return path.is_file() and path.stat().st_size > 0
        return {obj: [populated(slots[i] / '.rustfs.sys' / obj / 'xl.meta') for i in indices] for obj in meta}


    def replacement(st):
        src = w / 'fixture'
        src.mkdir()
        payload = os.urandom(1048576)
        (src / 'payload').write_bytes(payload)
        admin = '/rustfs/admin/v4/heal/replacement-recovery'
        with engine('initial'):
            backend = api('/minio/admin/v3/info')['backend']
            assert all(backend[k] == v for k, v in dict(onlineDisks=8, offlineDisks=0, standardSCParity=2, totalSets=[1], totalDrivesPerSet=[8]).items()), backend
            r('init'); r('backup', '.', cwd=src)
            before = shards(range(8))
            assert all(all(copies) for copies in before.values()), before
            snapshots = json.loads(r('snapshots', '--json', stdout=s.PIPE).stdout)
            assert len(snapshots) == 1
            seen = {v['taskId'] for v in api(admin)['local']['records']}
        for i in pair:
            unmount(slots[i])
            fresh = P(tempfile.mkdtemp(prefix='new-pr79.', dir=roots[i]))
            st.callback(remove_fixture, fresh, fresh.parent, fresh.stat().st_dev)
            run('mount', '--bind', fresh, slots[i]); st.callback(unmount, slots[i])
        empty = shards(pair)
        assert not any(any(copies) for copies in empty.values())
        with engine('replacement'):
            expected_targets = {str(slots[i]) for i in pair}
            for _ in range(55):
                local = api(admin)['local']
                found = [v for v in local['records'] if v['taskId'] not in seen and set(v['targetSlots']) == expected_targets]
                states = [v['state'] for v in found]
                done = local['definitive'] and states == ['completed']
                if done or any(x in ('failed', 'blocked') for x in states):
                    break
                time.sleep(.9)
            after = shards(pair)
            r('check', '--read-data')
            actual = json.loads(r('snapshots', '--json', stdout=s.PIPE).stdout)
            assert [x['id'] for x in actual] == [snapshots[0]['id']]
            r('restore', snapshots[0]['id'], '--target', w / 'restore')
            assert (w / 'restore/payload').read_bytes() == payload
            evidence = dict(artifact=digest, states=states, complete=done, before=before, empty=empty,
                            after=after, checked_restore=True, pair=list(pair), snapshot=snapshots[0]['id'])
            return evidence

    def copied_format(st):
        src = w/'fixture'; src.mkdir(); data = os.urandom(1048576); (src/'payload').write_bytes(data)
        fmt = P('.rustfs.sys/format.json')
        with engine('baseline'):
            r('init'); r('backup', '.', cwd=src)
            snaps = json.loads(r('snapshots', '--json', stdout=s.PIPE).stdout)
            assert len(snaps) == 1
            donor = (slots[0]/fmt).read_bytes(); original = (slots[1]/fmt).read_bytes()
            assert json.loads(donor)['xl']['this'] != json.loads(original)['xl']['this']
        original_mount = out('findmnt','-rn','-M',slots[1],'-o','FSROOT')
        original_dir = roots[1]/P(original_mount).name
        assert original_dir.parent == roots[1] and original_dir.name.startswith('orig-pr79.')
        assert (original_dir/fmt).read_bytes() == original
        unmount(slots[1]); fresh = P(tempfile.mkdtemp(prefix='new-pr79.', dir=roots[1])); st.callback(remove_fixture, fresh, fresh.parent, fresh.stat().st_dev)
        run('mount','--bind',fresh,slots[1]); st.callback(unmount,slots[1]); (slots[1]/fmt).parent.mkdir()
        (slots[1]/fmt).write_bytes(donor)
        log_path = w/'negative.log'
        with log_path.open('w') as log:
            child=s.Popen([rust,'server','--address',addr,*slots],cwd=w,env=env,stdout=log,stderr=log)
            try:
                try: code=child.wait(timeout=20)
                except s.TimeoutExpired: raise RuntimeError('copied-identity start did not fail closed within deadline')
            finally:
                if child.poll() is None: child.terminate(); child.wait(timeout=10)
        assert code != 0, code
        raw = log_path.read_text().splitlines()
        diagnostics = [line for line in raw if line.startswith('{') and json.loads(line).get('stage') == 'local_disk_initialization' and json.loads(line).get('error') == 'InconsistentDisk']
        assert len(diagnostics) == 1, 'expected typed InconsistentDisk during local disk initialization'
        with socket.socket() as check:
            assert check.connect_ex(('127.0.0.1', 19680)) != 0
        assert (slots[1]/fmt).read_bytes()==donor
        unmount(slots[1]);run('mount','--bind',original_dir,slots[1]);st.callback(unmount,slots[1])
        with engine('original-disks'):
            r('check','--read-data');r('restore',snaps[0]['id'],'--target',w/'restore')
            assert (w/'restore/payload').read_bytes()==data and (slots[1]/fmt).read_bytes()==original
        evidence = dict(artifact=digest,rejected=True,exit_code=code,original_restore=True,snapshot=snaps[0]['id'],diagnostic='InconsistentDisk')
        return evidence

    def full_pool(st):
        groups = [str(w / 'slot{0...3}'), str(w / 'slot{4...7}')]
        info = '/minio/admin/v3/info'
        reb = '/rustfs/admin/v3/rebalance/'
        src = w / 'fixture'; src.mkdir()
        data = os.urandom(32 * 1024 * 1024); (src / 'payload').write_bytes(data)
        with engine('pool-0', groups[:1]):
            before = api(info)['backend']
            assert before['totalSets'] == [1] and before['totalDrivesPerSet'] == [4] and before['standardSCParity'] == 2
            r('init'); r('backup', '.', cwd=src)
            repo = r('cat', 'config', stdout=s.PIPE).stdout
            snaps = json.loads(r('snapshots', '--json', stdout=s.PIPE).stdout)
            assert len(snaps) == 1
        with engine('pool-0-and-1', groups):
            after = api(info)['backend']
            assert after['totalSets'] == [1, 1] and after['totalDrivesPerSet'] == [4, 4] and after['standardSCParity'] == 2
            assert r('cat', 'config', stdout=s.PIPE).stdout == repo
            start = api(reb+'start', 'POST')
            for _ in range(55):
                status = api(reb+'status')
                assert status['id'] == start['id'] and len(status['pools'])==2
                pools = status['pools']
                if not any(x['status'] in ('Started', 'Running', 'Active') or x['stopping'] for x in pools):
                    break
                time.sleep(1)
            assert pools[0]['status'] == 'Completed' and pools[0]['progress']['objects'] > 0 and pools[0]['progress']['bytes'] > 0
            assert not any(p['stopping'] or p['lastError'] or p['cleanupWarnings']['count'] for p in pools)
            r('check', '--read-data')
            actual = json.loads(r('snapshots', '--json', stdout=s.PIPE).stdout)
            assert [x['id'] for x in actual] == [snaps[0]['id']]
            r('restore', snaps[0]['id'], '--target', w/'restore')
            assert (w/'restore/payload').read_bytes() == data
            evidence = dict(artifact=digest, original_sets=before['totalSets'], final_sets=after['totalSets'],
                            original_width=before['totalDrivesPerSet'], final_width=after['totalDrivesPerSet'],
                            parity=after['standardSCParity'], checked_restore=True, snapshot=snaps[0]['id'],
                            rebalance=status)
        return evidence

    def upgrade(st):
        src = w/'fixture'
        src.mkdir()
        file = src/'payload'
        before = os.urandom(1048576)
        after = before + os.urandom(1048576)
        file.write_bytes(before)
        file.chmod(0o640)
        expected_stat = (0o640, file.stat().st_uid, file.stat().st_gid)

        def snapshot_ids():
            return {x['id'] for x in json.loads(r('snapshots', '--json', stdout=s.PIPE).stdout)}

        def restore(id_, expected, label):
            target = w/label
            r('restore', id_, '--target', target)
            result = target/'payload'
            info = result.stat()
            assert result.read_bytes() == expected
            assert (stat.S_IMODE(info.st_mode), info.st_uid, info.st_gid) == expected_stat

        with engine('old', executable=baseline):
            r('init'); r('backup', '.', cwd=src)
            config = r('cat', 'config', stdout=s.PIPE).stdout
            old, = snapshot_ids()
        with engine('candidate'):
            assert r('cat', 'config', stdout=s.PIPE).stdout == config and snapshot_ids() == {old}
            r('check', '--read-data'); restore(old, before, 'old-on-candidate')
            file.write_bytes(after)
            r('backup', '.', cwd=src)
            written = snapshot_ids()
            assert old in written
            new, = written - {old}
        with engine('candidate-restarted'):
            assert snapshot_ids() == {old, new}
            r('check', '--read-data'); restore(new, after, 'new-after-restart')
        with engine('rollback', executable=baseline):
            assert r('cat', 'config', stdout=s.PIPE).stdout == config and snapshot_ids() == {old, new}
            r('check', '--read-data')
            restore(old, before, 'rollback-old')
            restore(new, after, 'rollback-new')
        return dict(artifact=digest, baseline=baseline_digest, old_snapshot=old, new_snapshot=new,
                    same_repository=True, checked_restore=True, checked_rollback=True)

    run_case = {"pair": replacement, "copied-format": copied_format, "full-pool": full_pool, "upgrade": upgrade}[mode]
    with c.ExitStack() as st:
        st.callback(key.unlink, missing_ok=True)
        st.callback(pw.unlink, missing_ok=True)
        run('openssl', 'req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '1', '-subj', '/CN=localhost',
            '-addext', 'subjectAltName=IP:127.0.0.1,DNS:localhost', '-keyout', key, '-out', cert,
            stdout=s.DEVNULL, stderr=s.DEVNULL)
        pw.write_text(secrets.token_hex(24) + '\n')
        for i in range(8):
            d, = out('blkid', '-t', f'LABEL=ap36-lab-{i}', '-o', 'device').splitlines()
            assert out('lsblk', '-dnro', 'TYPE,SIZE,FSTYPE,SERIAL', d).split() == ['disk', '20G', 'crypto_LUKS', f'vdisk{i+2}']
            assert len(out('lsblk', '-nro', 'NAME', d).splitlines()) == 1
            mapper = f'ap36-qual-{w.name.split(".")[1]}-{i}'
            run('cryptsetup', 'open', '--key-file', '/opt/ubos-lab/ap36-clean-v1/luks.key', d, mapper)
            st.callback(run, 'cryptsetup', 'close', mapper)
            root, endpoint = w / f'disk{i}', w / f'slot{i}'
            root.mkdir(); endpoint.mkdir()
            run('mount', '-t', 'xfs', '-o', 'nodev,nosuid', '/dev/mapper/' + mapper, root)
            st.callback(unmount, root)
            assert out('findmnt', '-rn', '-M', root, '-o', 'SOURCE,FSTYPE') == f'/dev/mapper/{mapper} xfs'
            assert out('lsblk', '-snro', 'TYPE,MAJ:MIN', '/dev/mapper/'+mapper).splitlines()[-1].split() == ['disk', out('lsblk','-dnro','MAJ:MIN',d)]
            roots.append(root)
            orig = P(tempfile.mkdtemp(prefix='orig-pr79.', dir=root))
            st.callback(remove_fixture, orig, root, root.stat().st_dev)
            run('mount', '--bind', orig, endpoint)
            st.callback(unmount, endpoint)
            slots.append(endpoint)
        assert len({p.stat().st_dev for p in slots}) == 8
        evidence = run_case(st)
    require(not any(P('/dev/mapper').glob(f'ap36-qual-{w.name.split(".")[1]}-*')), "test mapper not closed")
    return evidence


def main():
    parser = argparse.ArgumentParser(description="Isolated RustFS VM qualification. Never selects or changes a repository pin.")
    parser.add_argument('mode', choices=['pair', 'matrix', 'full-pool', 'copied-format', 'upgrade', 'validate-matrix'])
    parser.add_argument('--manifest', type=P, required=True)
    parser.add_argument('--binary', type=P)
    parser.add_argument('--baseline-manifest', type=P)
    parser.add_argument('--baseline-binary', type=P)
    parser.add_argument('--pair', type=int, nargs=2, default=(0, 1))
    parser.add_argument('--evidence', type=P, help='existing evidence for validate-matrix')
    args = parser.parse_args()
    if args.mode == 'validate-matrix':
        require(args.evidence is not None, 'supply a matrix evidence file')
        rows = validate_matrix(json.loads(args.evidence.read_text()), manifest(args.manifest)['binary_sha256'])
        print(f'{len(rows)} replacement pairs verified')
        return 0
    require(args.binary is not None and 0 <= args.pair[0] < args.pair[1] < 8, 'invalid binary or pair')
    require(args.mode != 'upgrade' or (args.baseline_binary and args.baseline_manifest), 'upgrade requires both baseline inputs')
    require(__debug__ and socket.gethostname() == 'ur-backupos-dev' and os.geteuid() == 0
            and os.readlink('/proc/self/ns/mnt') != os.readlink('/proc/1/ns/mnt'), 'wrong host, user, mount namespace or Python mode')
    os.umask(0o077)
    import fcntl
    with trusted(LAB/'ap36-operation.lock').open('r+') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        digest = verify_binary(args.binary, args.manifest)
        with trusted(RESTIC).open('rb') as restic:
            require(hashlib.file_digest(restic, 'sha256').hexdigest() == RESTIC_DIGEST, 'wrong restic binary')
        baseline_digest = verify_binary(args.baseline_binary, args.baseline_manifest) if args.mode == 'upgrade' else None
        root = P(tempfile.mkdtemp(prefix='ap36-qualification.', dir=LAB))
        print(f'artifacts: {root}', flush=True)
        pairs = list(itertools.combinations(range(8), 2)) if args.mode == 'matrix' else [tuple(args.pair)]
        results = []
        for pair in pairs:
            w = P(tempfile.mkdtemp(prefix='case.', dir=root))
            print(f'testing {args.mode}: {pair}', flush=True)
            row = qualify(w, args.binary, digest, 'pair' if args.mode == 'matrix' else args.mode,
                          pair, args.baseline_binary, baseline_digest)
            (w/'observed.json').write_text(json.dumps(row, sort_keys=True) + '\n')
            print(json.dumps(row, sort_keys=True), flush=True)
            results.append(row)
            if args.mode in ('pair', 'matrix') and not (row['complete'] and all(all(v) for v in row['after'].values())):
                return 3
        if args.mode == 'matrix':
            results = validate_matrix(results, digest)
        (root/'verified.json').write_text(json.dumps(results, sort_keys=True, indent=2) + '\n')
        print(f'Cleanup complete; evidence: {root}/verified.json', flush=True)
    return 0


if __name__ == '__main__':
    def stop(_number, _frame):
        raise SystemExit('qualification interrupted')
    signal.signal(signal.SIGTERM, stop)
    try:
        sys.exit(main())
    except (OSError, ValueError, KeyError, s.SubprocessError) as exc:
        sys.exit(f'qualification failed: {exc}')
