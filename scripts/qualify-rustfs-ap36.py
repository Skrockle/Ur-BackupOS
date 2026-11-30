#!/usr/bin/env python3
"""Validate AP36 replacement evidence; the isolated VM driver can produce it."""
import argparse
from collections import namedtuple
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


Mount = namedtuple('Mount', 'target root device private')


def parse_mountinfo(text):
    def unescape(field):
        return re.sub(r'\\([0-7]{3})', lambda m: chr(int(m[1], 8)), field)

    rows = []
    for line in text.splitlines():
        before, sep, after = line.partition(' - ')
        cols = before.split()
        require(sep and len(cols) >= 6 and len(after.split()) == 3 and re.fullmatch(r'\d+:\d+', cols[2]),
                'invalid mountinfo record')
        target, root = P(unescape(cols[4])), P(unescape(cols[3]))
        require(target.is_absolute() and root.is_absolute(), 'invalid mountinfo path')
        private = not any(x.startswith(('shared:', 'master:', 'propagate_from:')) for x in cols[6:])
        rows.append(Mount(target, root, cols[2], private))
    require(any(x.target == P('/') for x in rows), 'mountinfo missing root')
    return rows


def mounts():
    return parse_mountinfo(P('/proc/self/mountinfo').read_text())


def require_private_lab(rows):
    related = [x for x in rows if LAB.is_relative_to(x.target) or x.target.is_relative_to(LAB)]
    require(related and all(x.private for x in related), 'lab mount tree is not private')


def require_detached(rows, path, device, fsroot):
    # Reject both nested foreign mountpoints and aliases of this fixture on its device.
    require(not any(x.target.is_relative_to(path) or
                    (x.device == device and x.root.is_relative_to(fsroot)) for x in rows),
            f'fixture not fully detached: {path}')


def mount_at(rows, target):
    found = [x for x in rows if x.target == target]
    require(len(found) <= 1, f'multiple mounts at {target}')
    return found[0] if found else None


def require_empty_mountpoint(target):
    rows = mounts()
    require_private_lab(rows)
    require(not any(x.target.is_relative_to(target) for x in rows), f'mountpoint not empty: {target}')


def unmount_owned(target, device, root):
    for _ in range(4):
        rows = mounts()
        require_private_lab(rows)
        existing = mount_at(rows, target)
        require(not any(x.target != target and x.target.is_relative_to(target) for x in rows),
                f'refusing unmount over nested mount: {target}')
        if existing is None:
            return
        require(existing == Mount(target, root, device, True), f'wrong mount identity: {target}')
        try:
            s.run(['umount', '--', target], stderr=s.DEVNULL, timeout=5)
        except s.TimeoutExpired:
            pass
        time.sleep(.25)
    require(mount_at(mounts(), target) is None, f'mount still busy: {target}')


def device_id(number):
    return f'{os.major(number)}:{os.minor(number)}'


def kernel_mapper(name, block_root=P('/sys/block')):
    # A udev node under /dev/mapper can lag behind kernel device-mapper state:
    # absence of the node is not proof that no mapping exists.
    try:
        entries = sorted(block_root.iterdir())
    except OSError:
        return None
    for entry in entries:
        naming = entry / 'dm' / 'name'
        try:
            if naming.is_file() and naming.read_text().strip() == name:
                return entry
        except OSError:
            continue
    return None


def mapper_device(mapper, disk):
    info = mapper.stat()
    require(stat.S_ISBLK(info.st_mode), 'mapper is not a block device')
    ident = device_id(info.st_rdev)
    backing, = (P('/sys/dev/block')/ident/'slaves').iterdir()
    require((backing/'dev').read_text().strip() == device_id(disk.stat().st_rdev), 'wrong mapper backing device')
    return ident


def close_mapper(mapper, disk):
    ident = None
    if os.path.lexists(mapper):
        ident = mapper_device(mapper, disk)
    elif kernel_mapper(mapper.name) is None:
        return
    if ident is not None:
        require(not any(m.device == ident for m in mounts()), f'mapper still mounted: {mapper}')
    s.run(['cryptsetup', 'close', mapper.name], check=True, timeout=8)
    require(not os.path.lexists(mapper) and kernel_mapper(mapper.name) is None,
            f'mapper still present: {mapper}')


def prepare_mount(st, target, device, root, *command):
    require_empty_mountpoint(target)
    st.callback(unmount_owned, target, device, root)
    run(*command)
    require(mount_at(mounts(), target) == Mount(target, root, device, True), f'wrong mount: {target}')


def remove_fixture(path, root, device):
    require(path.parent == root and re.fullmatch(r'(orig|new)-pr79\.[a-z0-9_]+', path.name)
            and path.resolve(strict=True) == path and device_id(path.stat().st_dev) == device
            and device_id(root.stat().st_dev) == device, 'refusing cleanup outside the owned fixture')
    rows = mounts()
    require_private_lab(rows)
    require(mount_at(rows, root) == Mount(root, P('/'), device, True), 'fixture filesystem changed')
    require_detached(rows, path, device, P('/')/path.name)
    shutil.rmtree(path)


class interrupts:
    # SIGTERM/SIGINT waehrend des Server-Teardowns werden aufgeschoben:
    # Escalation und Reaping laufen zuerst zu Ende, erst danach wird abgebrochen.
    deferred = False
    pending = False

    @classmethod
    def stop(cls, _number, _frame):
        if cls.deferred:
            cls.pending = True
            return
        raise SystemExit('qualification interrupted')


@c.contextmanager
def server_process(arguments, **kwargs):
    proc = None
    try:
        proc = s.Popen(arguments, **kwargs)
        yield proc
    finally:
        if proc is not None:
            interrupts.deferred = True
            try:
                if proc.poll() is None:
                    proc.terminate()
                try:
                    proc.wait(8)
                except s.TimeoutExpired:
                    proc.kill()
                    proc.wait(4)
            finally:
                interrupts.deferred = False
                if interrupts.pending:
                    raise SystemExit('qualification interrupted')


def verify_upgrade_artifacts(candidate, baseline):
    require(candidate != baseline, 'upgrade requires distinct artifacts')


def verify_rebalance(pools):
    require([p['id'] for p in pools] == [0, 1] and [p['status'] for p in pools] == ['Completed', 'None']
            and all(not (p['stopping'] or p['lastError'] or p['cleanupWarnings']['count']) for p in pools)
            and pools[0]['progress']['objects'] > 0 and pools[0]['progress']['bytes'] > 0
            and pools[1]['progress'] is None, 'unexpected terminal rebalance result')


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
            command = [executable, 'server', '--address', addr, *(volumes or slots)]
            with server_process(command, cwd=w, env=env, stdout=log, stderr=log) as proc:
                for _ in range(90):
                    assert proc.poll() is None, (label, proc.returncode)
                    if s.run(['curl', '--noproxy', '*', '--cacert', cert, '-fsS', '--max-time', '1',
                              f'https://{addr}/health/ready'], stdout=s.DEVNULL, stderr=s.DEVNULL,
                             timeout=2).returncode == 0:
                        break
                    time.sleep(.2)
                else:
                    raise RuntimeError('readiness timeout: ' + label)
                assert P(f'/proc/{proc.pid}/exe').resolve() == executable
                yield

    def original_device(path):
        return device_id(path.parent.stat().st_dev)

    def bind_fixture(st, source, target):
        prepare_mount(st, target, original_device(source), P('/')/source.name,
                      'mount', '--bind', source, target)

    def replace_fixture(st, i):
        original = mount_at(mounts(), slots[i])
        require(original and original.device == device_id(roots[i].stat().st_dev)
                and original.root.parent == P('/') and original.root.name.startswith('orig-pr79.'),
                'original slot mount identity unavailable')
        unmount_owned(slots[i], original.device, original.root)
        fresh = P(tempfile.mkdtemp(prefix='new-pr79.', dir=roots[i]))
        st.callback(remove_fixture, fresh, roots[i], original.device)
        bind_fixture(st, fresh, slots[i])
        return original

    meta = METADATA


    def shards(indices):
        def populated(path):
            # Evidence is nonempty per-slot file presence, not decoding one erasure shard.
            try:
                info = path.lstat()
            except FileNotFoundError:
                return False
            return stat.S_ISREG(info.st_mode) and info.st_size > 0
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
            replace_fixture(st, i)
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
                            after=after, checked_restore=True, pair=list(pair), snapshot=snapshots[0]['id'],
                            metadata_observation='nonempty-files-at-exact-object-paths')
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
        prior = replace_fixture(st, 1)
        (slots[1]/fmt).parent.mkdir()
        (slots[1]/fmt).write_bytes(donor)
        log_path = w/'negative.log'
        with log_path.open('w') as log:
            command = [rust, 'server', '--address', addr, *slots]
            with server_process(command, cwd=w, env=env, stdout=log, stderr=log) as child:
                code = child.wait(timeout=20)
        assert code != 0, code
        raw = log_path.read_text().splitlines()
        diagnostics = [line for line in raw if line.startswith('{') and json.loads(line).get('stage') == 'local_disk_initialization' and json.loads(line).get('error') == 'InconsistentDisk']
        assert len(diagnostics) == 1, 'expected typed InconsistentDisk during local disk initialization'
        with socket.socket() as check:
            assert check.connect_ex(('127.0.0.1', 19680)) != 0
        assert (slots[1]/fmt).read_bytes()==donor
        fresh = mount_at(mounts(), slots[1])
        require(fresh and fresh.device == prior.device and fresh.root.name.startswith('new-pr79.'),
                'unexpected replacement slot mount')
        unmount_owned(slots[1], fresh.device, fresh.root)
        bind_fixture(st, original_dir, slots[1])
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
            verify_rebalance(pools)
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
            disk = P(d)
            mapper = P('/dev/mapper')/f'ap36-qual-{w.name.split(".")[1]}-{i}'
            require(not os.path.lexists(mapper), f'mapper already exists: {mapper}')
            st.callback(close_mapper, mapper, disk)
            run('cryptsetup', 'open', '--key-file', trusted(LAB/'ap36-clean-v1/luks.key'), disk, mapper.name)
            device = mapper_device(mapper, disk)
            root, endpoint = w / f'disk{i}', w / f'slot{i}'
            root.mkdir(); endpoint.mkdir()
            prepare_mount(st, root, device, P('/'), 'mount', '-t', 'xfs', '-o', 'nodev,nosuid', mapper, root)
            roots.append(root)
            orig = P(tempfile.mkdtemp(prefix='orig-pr79.', dir=root))
            st.callback(remove_fixture, orig, root, device)
            bind_fixture(st, orig, endpoint)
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
    require_private_lab(mounts())
    os.umask(0o077)
    import fcntl
    with trusted(LAB/'ap36-operation.lock').open('r+') as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        digest = verify_binary(args.binary, args.manifest)
        with trusted(RESTIC).open('rb') as restic:
            require(hashlib.file_digest(restic, 'sha256').hexdigest() == RESTIC_DIGEST, 'wrong restic binary')
        baseline_digest = verify_binary(args.baseline_binary, args.baseline_manifest) if args.mode == 'upgrade' else None
        if args.mode == 'upgrade':
            verify_upgrade_artifacts(digest, baseline_digest)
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
    signal.signal(signal.SIGTERM, interrupts.stop)
    signal.signal(signal.SIGINT, interrupts.stop)
    try:
        sys.exit(main())
    except (OSError, ValueError, KeyError, RuntimeError, s.SubprocessError) as exc:
        sys.exit(f'qualification failed: {exc}')
