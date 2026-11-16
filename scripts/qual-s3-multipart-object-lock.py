#!/usr/bin/env python3
"""Opt-in RustFS multipart/Object Lock probe; only a new loopback instance.

Run with development-only boto3 and absolute paths to the pinned RustFS and
restic executables: --run --rustfs /absolute/rustfs --restic /absolute/restic.
The probe never accepts an endpoint or existing credentials. It creates a
private temporary instance and synthetic keys, and stops the child before cleanup.
"""

import argparse
import concurrent.futures
import hashlib
import json
import os
from pathlib import Path
import secrets
import shutil
import signal
import socket
import ssl
import stat
import subprocess
import tempfile
import threading
import time
import urllib.parse
import urllib.request
import urllib.error
from datetime import datetime, timedelta, timezone

PIN = "316894c467167288384c0a8512deba4b7d5be0adc301670d29c79730c5029198"
PIN_SIZE = 375717688
RESTIC_PIN = "0196ad084c189da99b47cc6dfab3a738d5196949864034851faa86d0b233800e"
RESTIC_SIZE = 62096896
PART = 6 * 1024 * 1024


def run_openssl(args, cwd):
    subprocess.run(["openssl", *args], cwd=cwd, check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
                   timeout=15)


def make_tls(root):
    tls = root / "tls"
    tls.mkdir(mode=0o700)
    run_openssl(["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2",
                 "-subj", "/CN=synthetic-multipart-test-ca", "-keyout", "ca.key",
                 "-out", "ca.pem", "-addext", "basicConstraints=critical,CA:TRUE"], tls)
    run_openssl(["req", "-newkey", "rsa:2048", "-nodes", "-subj", "/CN=127.0.0.1",
                 "-keyout", "rustfs_key.pem", "-out", "server.csr"], tls)
    (tls / "server.ext").write_text("subjectAltName=IP:127.0.0.1\nextendedKeyUsage=serverAuth\n")
    run_openssl(["x509", "-req", "-in", "server.csr", "-CA", "ca.pem", "-CAkey", "ca.key",
                 "-CAcreateserial", "-days", "1", "-extfile", "server.ext",
                 "-out", "rustfs_cert.pem"], tls)
    run_openssl(["req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "2",
                 "-subj", "/CN=synthetic-untrusted-ca", "-keyout", "wrong-ca.key",
                 "-out", "wrong-ca.pem", "-addext", "basicConstraints=critical,CA:TRUE"], tls)
    for file in tls.iterdir():
        file.chmod(0o600)
    return tls


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


def require(condition, detail):
    if not condition:
        raise RuntimeError(detail)


def require_local_target(url, port):
    try:
        parsed = urllib.parse.urlsplit(url)
        valid = (parsed.scheme == "https" and parsed.hostname == "127.0.0.1" and parsed.port == port
                 and parsed.username is None and parsed.password is None and not parsed.fragment)
    except ValueError:
        valid = False
    require(valid, "request left the isolated TLS endpoint")


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, request, fp, code, msg, headers, newurl):
        return None


def restrict_client(client, port):
    client.meta.events.register("before-send.s3", lambda request, **_: require_local_target(request.url, port))
    return client


def denied(fn, label):
    from botocore.exceptions import ClientError
    try:
        fn()
    except ClientError as exc:
        code = exc.response.get("ResponseMetadata", {}).get("HTTPStatusCode")
        require(code == 403, f"{label}: expected 403, got {code}")
        return
    raise RuntimeError(f"{label}: request unexpectedly succeeded")


def missing(fn, label):
    from botocore.exceptions import ClientError
    try:
        fn()
    except ClientError as exc:
        code = exc.response.get("ResponseMetadata", {}).get("HTTPStatusCode")
        require(code == 404, f"{label}: expected 404, got {code}")
        return
    raise RuntimeError(f"{label}: request unexpectedly succeeded")


def versions(client, bucket, key):
    result = client.list_object_versions(Bucket=bucket, Prefix=key)
    require(not result.get("IsTruncated", False), "unexpected version pagination")
    return [v for v in result.get("Versions", []) if v["Key"] == key]


def protected(client, bucket, key, version):
    retention = client.get_object_retention(Bucket=bucket, Key=key, VersionId=version)["Retention"]
    require(retention.get("Mode") == "COMPLIANCE", "multipart version not protected")
    require(retention["RetainUntilDate"] > datetime.now(timezone.utc) + timedelta(hours=23),
            "multipart retention unexpectedly short")


def multipart(client, bucket, key, parts):
    upload = client.create_multipart_upload(Bucket=bucket, Key=key)["UploadId"]
    completed = []
    for number, data in enumerate(parts, 1):
        result = client.upload_part(Bucket=bucket, Key=key, UploadId=upload,
                                    PartNumber=number, Body=data)
        completed.append({"PartNumber": number, "ETag": result["ETag"]})
    result = client.complete_multipart_upload(Bucket=bucket, Key=key, UploadId=upload,
                                              MultipartUpload={"Parts": completed})
    return result["VersionId"]


def admin_request(port, ca, access, secret, path, params, payload=None):
    # RustFS-specific management endpoint; botocore supplies the signer.
    from botocore.auth import S3SigV4Auth
    from botocore.awsrequest import AWSRequest
    from botocore.credentials import Credentials
    query = urllib.parse.urlencode(sorted(params.items()))
    url = f"https://127.0.0.1:{port}/rustfs/admin/v3/{path}?{query}"
    require_local_target(url, port)
    body = b"" if payload is None else json.dumps(payload, separators=(",", ":")).encode()
    request = AWSRequest(method="PUT", url=url, data=body, headers={"Content-Type": "application/json"})
    S3SigV4Auth(Credentials(access, secret), "s3", "us-east-1").add_auth(request)
    prepared = request.prepare()
    http_request = urllib.request.Request(prepared.url, data=body, method="PUT", headers=dict(prepared.headers))
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect(),
                                         urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=str(ca))))
    try:
        with opener.open(http_request, timeout=10) as response:
            require(response.status == 200, "isolated IAM setup failed")
            require(len(response.read(65537)) <= 65536, "isolated IAM response exceeded limit")
    except urllib.error.HTTPError as exc:
        raise RuntimeError(f"isolated IAM setup rejected with HTTP {exc.code}") from None
    except urllib.error.URLError:
        raise RuntimeError("isolated IAM transport unavailable") from None


def setup_source(port, ca, admin_access, admin_secret, bucket, prefix, make_client):
    policy = "qual-multipart-" + secrets.token_hex(8)
    access = "LAB" + secrets.token_hex(8).upper()
    secret = secrets.token_hex(32)
    obj = [f"arn:aws:s3:::{bucket}", f"arn:aws:s3:::{bucket}/{prefix}/*"]
    locks = [f"arn:aws:s3:::{bucket}/{prefix}/locks/*"]
    doc = {"Version": "2012-10-17", "Statement": [
        {"Effect": "Allow", "Action": ["s3:DeleteObject", "s3:AbortMultipartUpload"], "Resource": locks},
        {"Effect": "Allow", "Action": ["s3:GetObject", "s3:PutObject", "s3:ListBucket", "s3:GetBucketLocation"],
         "Resource": obj}]}
    admin_request(port, ca, admin_access, admin_secret, "add-canned-policy", {"name": policy}, doc)
    admin_request(port, ca, admin_access, admin_secret, "add-user", {"accessKey": access},
                  {"secretKey": secret, "status": "enabled"})
    admin_request(port, ca, admin_access, admin_secret, "set-user-or-group-policy",
                  {"policyName": policy, "userOrGroup": access, "isGroup": "false"})
    return make_client(ca, access, secret), access, secret


def restic_probe(root, tls, port, executable, admin, source, bucket, access, secret):
    require(shutil.disk_usage(root).free > 1024 * 1024 * 1024, "insufficient space for isolated native probe")
    prefix = "src-a/restic-repo"
    config_key = prefix + "/config"
    source_dir = root / "native-source"
    source_dir.mkdir(mode=0o700)
    scratch = root / "native-scratch"
    scratch.mkdir(mode=0o700)
    path = source_dir / "synthetic.bin"
    digest = hashlib.sha256()
    # Use restic's supported maximum pack target; actual multipart is observed,
    # never inferred from payload size or the requested pack target.
    with path.open("wb") as file:
        for _ in range(144):
            block = os.urandom(1024 * 1024)
            digest.update(block)
            file.write(block)
    password = secrets.token_hex(32).encode() + b"\n"
    repo = f"s3:https://127.0.0.1:{port}/{bucket}/{prefix}"
    env = {"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "HOME": str(root), "TMPDIR": str(scratch),
           "AWS_ACCESS_KEY_ID": access, "AWS_SECRET_ACCESS_KEY": secret, "NO_PROXY": "*"}

    def invoke(args, expected=True):
        reader, writer = os.pipe()
        try:
            os.write(writer, password)
            os.close(writer)
            writer = -1
            command = [f"/proc/self/fd/{executable.fileno()}", "-r", repo, "--cacert", str(tls / "ca.pem"),
                       "--password-file", f"/proc/self/fd/{reader}", "--no-cache", "--pack-size", "128", *args]
            result = subprocess.run(command, env=env, cwd=root, pass_fds=(executable.fileno(), reader),
                                    stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=180)
        finally:
            os.close(reader)
            if writer >= 0:
                os.close(writer)
        if expected and result.returncode != 0:
            raise RuntimeError("native restic operation failed (output withheld)")
        if not expected and result.returncode == 0:
            raise RuntimeError("native restic unexpectedly accepted altered repository config")
        return result.stdout

    invoke(["init", "--repository-version", "2"])
    stop_polling = threading.Event()
    observations, failures = [], []

    def poll():
        while not stop_polling.is_set():
            try:
                result = admin.list_multipart_uploads(Bucket=bucket, Prefix=prefix + "/data/")
                require(not result.get("IsTruncated", False), "native multipart listing truncated")
                observations.append(len(result.get("Uploads", [])))
            except Exception:
                failures.append(True)
                return
            stop_polling.wait(0.05)

    watcher = threading.Thread(target=poll, daemon=True)
    watcher.start()
    try:
        invoke(["backup", str(source_dir)])
    finally:
        stop_polling.set()
        watcher.join(timeout=35)
    require(not watcher.is_alive() and not failures and observations, "native multipart observation failed")
    snapshots = json.loads(invoke(["snapshots", "--json"]))
    require(len(snapshots) == 1 and len(snapshots[0].get("id", "")) == 64, "native snapshot missing")
    snapshot = snapshots[0]["id"]
    original = admin.get_object(Bucket=bucket, Key=config_key)
    config_version = original["VersionId"]
    config_body = original["Body"].read(65537)
    require(len(config_body) <= 65536, "native config exceeded limit")
    protected(admin, bucket, config_key, config_version)
    denied(lambda: source.delete_object(Bucket=bucket, Key=config_key), "source restic config deletion")
    source.put_object(Bucket=bucket, Key=config_key, Body=b"synthetic-corrupt-config")
    invoke(["snapshots", "--json"], expected=False)
    require(admin.get_object(Bucket=bucket, Key=config_key, VersionId=config_version)["Body"].read() == config_body,
            "original protected native config changed")
    admin.put_object(Bucket=bucket, Key=config_key, Body=config_body)
    after = json.loads(invoke(["snapshots", "--json"]))
    require(len(after) == 1 and after[0].get("id") == snapshot, "snapshot did not return after config repair")
    def restore_checked(name):
        destination = root / name
        destination.mkdir(mode=0o700)
        invoke(["restore", snapshot, "--target", str(destination)])
        restored = destination / str(path).lstrip("/")
        with restored.open("rb") as file:
            restored_hash = hashlib.file_digest(file, "sha256").hexdigest()
        require(restored_hash == digest.hexdigest() and restored.stat().st_size == 144 * 1024 * 1024,
                "native restored content mismatch")

    restore_checked("native-restore")

    def after_restart():
        after_restart_snapshots = json.loads(invoke(["snapshots", "--json"]))
        require(len(after_restart_snapshots) == 1 and after_restart_snapshots[0].get("id") == snapshot,
                "native snapshot unavailable after restart")
        restore_checked("native-restore-after-restart")

    return ({"payload_bytes": 144 * 1024 * 1024, "backup_restore_verified": True,
             "multipart_observed": max(observations) > 0, "poll_samples": len(observations),
             "config_overwrite_accepted": True, "corrupt_config_rejected": True,
             "admin_version_recovery_restored_snapshot": True}, after_restart)


def exercise(client, source_factory, native_probe):
    from botocore.exceptions import ClientError
    bucket = "multipart-lock-" + secrets.token_hex(8)
    client.create_bucket(Bucket=bucket, ObjectLockEnabledForBucket=True)
    client.put_object_lock_configuration(Bucket=bucket, ObjectLockConfiguration={
        "ObjectLockEnabled": "Enabled", "Rule": {"DefaultRetention": {"Mode": "COMPLIANCE", "Days": 1}}})
    lock = client.get_object_lock_configuration(Bucket=bucket)["ObjectLockConfiguration"]
    require(lock["Rule"]["DefaultRetention"] == {"Mode": "COMPLIANCE", "Days": 1}, "retention differs")
    require(client.get_bucket_versioning(Bucket=bucket).get("Status") == "Enabled", "versioning not enabled")

    parts = [bytes([n]) * PART for n in (17, 42)] + [b"synthetic-last-part"]
    expected = b"".join(parts)
    key = "backup/full"
    version = multipart(client, bucket, key, parts)
    got = client.get_object(Bucket=bucket, Key=key, VersionId=version)["Body"].read()
    require(got == expected, "multipart content mismatch")
    protected(client, bucket, key, version)
    denied(lambda: client.delete_object(Bucket=bucket, Key=key, VersionId=version), "protected version deletion")
    require(client.get_object(Bucket=bucket, Key=key, VersionId=version)["Body"].read() == expected,
            "protected version changed after rejected delete")
    marker = client.delete_object(Bucket=bucket, Key=key)
    require(marker.get("DeleteMarker") is True and marker.get("VersionId"), "plain delete did not create a marker")
    missing(lambda: client.get_object(Bucket=bucket, Key=key), "current object after delete marker")
    require(client.get_object(Bucket=bucket, Key=key, VersionId=version)["Body"].read() == expected,
            "delete marker changed protected version")

    partial_key = "backup/incomplete"
    upload = client.create_multipart_upload(Bucket=bucket, Key=partial_key)["UploadId"]
    client.upload_part(Bucket=bucket, Key=partial_key, UploadId=upload, PartNumber=1, Body=parts[0])
    try:
        client.complete_multipart_upload(Bucket=bucket, Key=partial_key, UploadId=upload,
                                         MultipartUpload={"Parts": [{"PartNumber": 1, "ETag": '"invalid"'}]})
    except ClientError as exc:
        failure_status = exc.response.get("ResponseMetadata", {}).get("HTTPStatusCode")
        failure_code = exc.response.get("Error", {}).get("Code")
        require(isinstance(failure_status, int) and 400 <= failure_status < 500,
                "invalid manifest produced an unexpected server error")
    else:
        raise RuntimeError("invalid multipart manifest unexpectedly completed")
    require(not versions(client, bucket, partial_key), "failed multipart published an object")
    client.abort_multipart_upload(Bucket=bucket, Key=partial_key, UploadId=upload)
    try:
        client.list_parts(Bucket=bucket, Key=partial_key, UploadId=upload)
    except ClientError as exc:
        require(exc.response.get("ResponseMetadata", {}).get("HTTPStatusCode") == 404, "abort not confirmed")
    else:
        raise RuntimeError("aborted upload remains available")

    concurrent_key = "backup/concurrent"
    payloads = [[bytes([n]) * PART, bytes([n + 1]) * PART] for n in (65, 80)]
    with concurrent.futures.ThreadPoolExecutor(max_workers=2) as pool:
        futures = [pool.submit(multipart, client, bucket, concurrent_key, p) for p in payloads]
        ids = [future.result(timeout=90) for future in futures]
    require(len(set(ids)) == 2, "concurrent completions did not create distinct versions")
    observed = {v["VersionId"] for v in versions(client, bucket, concurrent_key)}
    require(observed == set(ids), "concurrent version inventory mismatch")
    current = client.get_object(Bucket=bucket, Key=concurrent_key)["Body"].read()
    require(current in [b"".join(payload) for payload in payloads], "concurrent current object is corrupt")
    for version_id, payload in zip(ids, payloads):
        got = client.get_object(Bucket=bucket, Key=concurrent_key, VersionId=version_id)["Body"].read()
        require(got == b"".join(payload), "concurrent version content mismatch")
        protected(client, bucket, concurrent_key, version_id)
        denied(lambda v=version_id: client.delete_object(Bucket=bucket, Key=concurrent_key, VersionId=v),
               "concurrent protected version deletion")

    source, source_access, source_secret = source_factory(bucket, "src-a")
    other, _, _ = source_factory(bucket, "src-b")
    source_key = "src-a/data/multipart"
    other_key = "src-b/data/control"
    other.put_object(Bucket=bucket, Key=other_key, Body=b"synthetic-other-source")
    require(other.get_object(Bucket=bucket, Key=other_key)["Body"].read() == b"synthetic-other-source",
            "foreign-source positive control failed")
    source_first = [b"A" * PART, b"B" * PART]
    source_second = [b"C" * PART, b"D" * PART]
    first_version = multipart(source, bucket, source_key, source_first)
    require(source.get_object(Bucket=bucket, Key=source_key)["Body"].read() == b"".join(source_first),
            "source could not read its first multipart object")
    denied(lambda: source.delete_object(Bucket=bucket, Key=source_key), "source data delete marker")
    denied(lambda: source.delete_object(Bucket=bucket, Key=source_key, VersionId=first_version),
           "source protected version deletion")
    denied(lambda: other.get_object(Bucket=bucket, Key=source_key), "foreign source read")
    denied(lambda: source.get_object(Bucket=bucket, Key=other_key), "reverse foreign source read")
    require(source.get_object(Bucket=bucket, Key=source_key)["Body"].read() == b"".join(source_first),
            "source delete denial did not preserve current object")
    second_version = multipart(source, bucket, source_key, source_second)
    require(first_version != second_version, "source overwrite did not yield a new version")
    require(source.get_object(Bucket=bucket, Key=source_key)["Body"].read() == b"".join(source_second),
            "source overwrite did not become current")
    require(client.get_object(Bucket=bucket, Key=source_key, VersionId=first_version)["Body"].read()
            == b"".join(source_first), "source overwrite damaged original version")
    protected(client, bucket, source_key, first_version)
    protected(client, bucket, source_key, second_version)
    incomplete = "src-a/data/aborted"
    pending = source.create_multipart_upload(Bucket=bucket, Key=incomplete)["UploadId"]
    source.upload_part(Bucket=bucket, Key=incomplete, UploadId=pending, PartNumber=1, Body=source_first[0])
    denied(lambda: source.abort_multipart_upload(Bucket=bucket, Key=incomplete, UploadId=pending),
           "source abort outside locks")
    remaining = client.list_parts(Bucket=bucket, Key=incomplete, UploadId=pending)
    require(len(remaining.get("Parts", [])) == 1, "denied source abort did not preserve the upload")
    client.abort_multipart_upload(Bucket=bucket, Key=incomplete, UploadId=pending)
    missing(lambda: client.list_parts(Bucket=bucket, Key=incomplete, UploadId=pending),
            "administrator abort of source upload")
    require(not versions(client, bucket, incomplete), "administratively aborted source upload published data")
    native_result, native_after_restart = native_probe(client, source, bucket, source_access, source_secret)
    result = {"parts": len(parts), "bytes": len(expected), "sha256": hashlib.sha256(expected).hexdigest(),
              "protected_versions": 5, "failed_manifest_published": False,
              "invalid_manifest_status": failure_status, "invalid_manifest_code": failure_code,
              "aborted_upload_unavailable": True, "concurrent_distinct_versions": len(ids),
              "plain_delete_hides_current_version": True, "original_version_readable": True,
              "source_delete_denied": True, "foreign_source_read_denied": True,
              "source_can_replace_current_version": True, "source_abort_data_denied": True,
              "restic": native_result}
    return result, (bucket, key, version, expected, concurrent_key, ids, payloads,
                    source, other, other_key, source_key, first_version, second_version,
                    source_first, source_second, native_after_restart)


def stop(proc):
    if proc.poll() is None:
        try:
            proc.terminate()
        except ProcessLookupError:
            pass
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=10)


def interrupted(_signum, _frame):
    raise SystemExit("isolated test interrupted")


def pinned(path, expected, size, label, parser):
    binary = Path(path)
    if not binary.is_absolute() or binary.is_symlink() or not binary.is_file() or binary.resolve() != binary:
        parser.error(f"{label} must be an absolute canonical regular file")
    executable = os.fdopen(os.open(binary, os.O_RDONLY | os.O_NOFOLLOW), "rb")
    info = os.fstat(executable.fileno())
    if not stat.S_ISREG(info.st_mode) or info.st_size != size or info.st_mode & 0o022:
        parser.error(f"{label} size or permissions rejected")
    if hashlib.file_digest(executable, "sha256").hexdigest() != expected:
        parser.error(f"{label} does not match the pinned digest")
    return executable


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--run", action="store_true", help="explicitly start an isolated local test instance")
    parser.add_argument("--rustfs", required=True, help="absolute path to pinned RustFS 1.0.5 binary")
    parser.add_argument("--restic", required=True, help="absolute path to pinned restic 0.19.1 binary")
    args = parser.parse_args()
    if not args.run:
        parser.error("--run is required")
    executable = pinned(args.rustfs, PIN, PIN_SIZE, "RustFS", parser)
    restic = pinned(args.restic, RESTIC_PIN, RESTIC_SIZE, "restic", parser)

    import boto3
    from botocore.config import Config
    from botocore.exceptions import BotoCoreError, ClientError, SSLError
    signal.signal(signal.SIGTERM, interrupted)
    with tempfile.TemporaryDirectory(prefix="urbackupos-multipart-") as directory:
        root = Path(directory).resolve(strict=True)
        os.chmod(root, 0o700)
        tls = make_tls(root)
        volume = root / "volume"
        volume.mkdir(mode=0o700)
        access, secret = secrets.token_hex(16), secrets.token_hex(32)
        (root / "access").write_text(access)
        (root / "secret").write_text(secret)
        (root / "access").chmod(0o600)
        (root / "secret").chmod(0o600)
        port = free_port()
        env = {"PATH": os.environ.get("PATH", "/usr/bin:/bin"), "HOME": directory,
               "RUSTFS_CONSOLE_ENABLE": "false", "RUST_LOG": "error"}
        command = [f"/proc/self/fd/{executable.fileno()}", "server", "--address", f"127.0.0.1:{port}",
                   "--tls-path", str(tls), "--access-key-file", str(root / "access"),
                   "--secret-key-file", str(root / "secret"), str(volume)]
        proc = None
        try:
            def make_client(ca, key=access, password=secret):
                client = boto3.client("s3", endpoint_url=f"https://127.0.0.1:{port}", verify=str(ca),
                                      aws_access_key_id=key, aws_secret_access_key=password, region_name="us-east-1",
                                      config=Config(signature_version="s3v4", s3={"addressing_style": "path"},
                                                    proxies={}, retries={"max_attempts": 0}, connect_timeout=2,
                                                    read_timeout=30, request_checksum_calculation="when_required"))
                return restrict_client(client, port)

            def start():
                child = subprocess.Popen(command, cwd=root, env=env, pass_fds=(executable.fileno(),),
                                         stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
                try:
                    client = make_client(tls / "ca.pem")
                    deadline = time.monotonic() + 45
                    while True:
                        require(child.poll() is None, "isolated RustFS process stopped during startup")
                        try:
                            client.list_buckets()
                            return child, client
                        except (BotoCoreError, ClientError):
                            if time.monotonic() >= deadline:
                                raise RuntimeError("isolated TLS endpoint did not become ready")
                            time.sleep(0.25)
                except BaseException:
                    stop(child)
                    raise

            proc, client = start()
            try:
                make_client(tls / "wrong-ca.pem").list_buckets()
            except SSLError:
                pass
            else:
                raise RuntimeError("wrong TLS CA unexpectedly trusted")
            result, saved = exercise(client, lambda bucket, prefix: setup_source(port, tls / "ca.pem", access,
                                                                                 secret, bucket, prefix, make_client),
                                     lambda admin, source, bucket, key, password: restic_probe(
                                         root, tls, port, restic, admin, source, bucket, key, password))
            stop(proc)
            proc, client = start()
            (bucket, key, version, expected, concurrent_key, ids, payloads, source, other, other_key, source_key,
             first_version, second_version, source_first, source_second, native_after_restart) = saved
            require(client.get_object(Bucket=bucket, Key=key, VersionId=version)["Body"].read() == expected,
                    "multipart version changed after restart")
            missing(lambda: client.get_object(Bucket=bucket, Key=key), "delete marker after restart")
            protected(client, bucket, key, version)
            denied(lambda: client.delete_object(Bucket=bucket, Key=key, VersionId=version),
                   "protected multipart deletion after restart")
            require(not versions(client, bucket, "backup/incomplete"), "aborted upload appeared after restart")
            require({v["VersionId"] for v in versions(client, bucket, concurrent_key)} == set(ids),
                    "concurrent versions changed after restart")
            for version_id, payload in zip(ids, payloads):
                require(client.get_object(Bucket=bucket, Key=concurrent_key, VersionId=version_id)
                        ["Body"].read() == b"".join(payload), "concurrent content changed after restart")
                protected(client, bucket, concurrent_key, version_id)
                denied(lambda v=version_id: client.delete_object(Bucket=bucket, Key=concurrent_key, VersionId=v),
                       "protected version deletion after restart")
            for version_id, payload in ((first_version, source_first), (second_version, source_second)):
                require(client.get_object(Bucket=bucket, Key=source_key, VersionId=version_id)["Body"].read()
                        == b"".join(payload), "source version changed after restart")
                protected(client, bucket, source_key, version_id)
            require(source.get_object(Bucket=bucket, Key=source_key)["Body"].read() == b"".join(source_second),
                    "source current value changed after restart")
            require(other.get_object(Bucket=bucket, Key=other_key)["Body"].read() == b"synthetic-other-source",
                    "foreign-source positive control failed after restart")
            denied(lambda: other.get_object(Bucket=bucket, Key=source_key), "foreign source read after restart")
            denied(lambda: source.get_object(Bucket=bucket, Key=other_key), "reverse foreign source read after restart")
            denied(lambda: source.delete_object(Bucket=bucket, Key=source_key), "source delete after restart")
            native_after_restart()
            result["wrong_ca_rejected"] = True
            result["restart_preserved_versions_and_retention"] = True
            result["restic"]["restart_snapshot_and_restore_verified"] = True
            print(json.dumps({"rustfs_sha256": PIN, "restic_sha256": RESTIC_PIN,
                              "boto3": boto3.__version__, "results": result}, sort_keys=True))
        finally:
            if proc is not None:
                stop(proc)
    executable.close()
    restic.close()


if __name__ == "__main__":
    main()
