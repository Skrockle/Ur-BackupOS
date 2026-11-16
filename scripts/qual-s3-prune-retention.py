#!/usr/bin/env python3
"""Prune-/Retention-Muster durch die Wartungsidentitaet (Issue #35, SEC-013-Vorarbeit).

(a) COMPLIANCE-Lock-Bucket: init + 2 Backups (Wartungsidentitaet), forget + prune —
    gesperrte Versionen scheitern mit 403, Reste und Repo-Benutzbarkeit dokumentiert.
(b) Policy-Bucket (per-Source-User append-only): Backups mit User-Creds, forget + prune
    ALS WARTUNGSIDENTITAET; NoncurrentVersionExpiration-Lifecycle als Platzfreigabe-Mechanik.
Credentials nur aus der 0600-Env-Datei. Destruktiv nur auf eigenen synthetischen Buckets.
"""

import hashlib
import hmac
import json
import os
import re
import secrets
import ssl
import subprocess
import tempfile
import time
import urllib.error
import urllib.request
from urllib.parse import quote

HOST = "127.0.0.1:9100"
REGION = "us-east-1"
ENV_FILE = os.path.expanduser("~/lab/rustfs-lab/rustfs.env")
RESTIC = os.path.expanduser("~/lab/nativelab/restic-ubos.1")
PASS_FILE = os.path.expanduser("~/lab/rustfs-lab/restic.env")
LAB_DIR = os.path.expanduser("~/lab/qual-prune-ap35")
MB = 1024 * 1024
BUCKET = None
CACHE_DIR = None
REPO = None
def canon_query(query):
    """AWS-Spec-Form: Keys+Values URI-encoded, sortiert, wertlos als k=."""
    pairs = []
    for p in query.split("&"):
        if not p:
            continue
        k, _, v = p.partition("=")
        pairs.append(quote(k, safe="") + "=" + quote(v, safe=""))
    return "&".join(sorted(pairs)) if query else ""


def sign(method, host, path, query="", payload=b"", extra=None, ak="", sk=""):
    """MinIO-kompatible Kanonisierung: kanonische Query == URL-Query (sortiert)."""
    from datetime import datetime, timezone
    now = datetime.now(timezone.utc)
    amzdate = now.strftime("%Y%m%dT%H%M%SZ")
    datestamp = now.strftime("%Y%m%d")
    phash = hashlib.sha256(payload).hexdigest()
    hdrs = {"host": host, "x-amz-content-sha256": phash, "x-amz-date": amzdate}
    for k, v in (extra or {}).items():
        hdrs[k.lower()] = v
    names = sorted(hdrs)
    canonical_headers = "".join(n + ":" + hdrs[n] + "\n" for n in names)
    signed_headers = ";".join(names)
    cq = canon_query(query)
    canonical_request = "\n".join([method, path, cq, canonical_headers, signed_headers, phash])
    scope = datestamp + "/" + REGION + "/s3/aws4_request"
    sts = "\n".join(["AWS4-HMAC-SHA256", amzdate, scope,
                     hashlib.sha256(canonical_request.encode()).hexdigest()])
    def h(key, msg):
        return hmac.new(key, msg.encode(), hashlib.sha256).digest()
    key = h(h(h(h(("AWS4" + sk).encode(), datestamp), REGION), "s3"), "aws4_request")
    sig = hmac.new(key, sts.encode(), hashlib.sha256).hexdigest()
    auth = "AWS4-HMAC-SHA256 Credential=" + ak + "/" + scope + ", SignedHeaders=" + signed_headers + ", Signature=" + sig
    headers = {"Authorization": auth, "x-amz-date": amzdate, "x-amz-content-sha256": phash}
    for k, v in (extra or {}).items():
        headers[k] = v
    return headers


def load_root_creds():
    creds = {}
    with open(ENV_FILE) as f:
        for line in f:
            if "=" in line:
                k, v = line.strip().split("=", 1)
                creds[k] = v
    return {"AK": creds["RUSTFS_ACCESS_KEY"], "SK": creds["RUSTFS_SECRET_KEY"]}


def mask(b):
    s = b.decode(errors="replace") if isinstance(b, bytes) else str(b)
    return s[:250]


def request(method, path, query="", payload=b"", creds=None, extra=None):
    headers = sign(method, HOST, path, query, payload, extra, creds["AK"], creds["SK"])
    url = "https://" + HOST + path
    if query:
        url += "?" + canon_query(query)
    req = urllib.request.Request(url, data=payload if payload else None,
                                 method=method, headers=headers)
    ctx = ssl.create_default_context(cafile=os.path.expanduser("~/lab/rustfs-lab/gen-certs/ca.pem"))
    try:
        with urllib.request.urlopen(req, timeout=30, context=ctx) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()


def expect(st, want, what, body=b""):
    if st != want:
        raise RuntimeError(what + ": status " + str(st) + " (erwartet " + str(want) + "): " + mask(body))


def list_versions(creds):
    st, body = request("GET", "/" + BUCKET, query="versions", creds=creds)
    expect(st, 200, "GET ?versions", body)
    text = body.decode(errors="replace")
    vers = []
    for chunk in re.findall(r"<Version>(.*?)</Version>", text, re.S):
        k = re.search(r"<Key>([^<]+)</Key>", chunk)
        v = re.search(r"<VersionId>([^<]+)</VersionId>", chunk)
        if k and v:
            vers.append((k.group(1), v.group(1)))
    markers = len(re.findall(r"<DeleteMarker>", text))
    return vers, markers


def restic_env(creds):
    env = dict(os.environ)
    env.update(
        AWS_ACCESS_KEY_ID=creds["AK"],
        AWS_SECRET_ACCESS_KEY=creds["SK"],
        AWS_DEFAULT_REGION=REGION,
        RESTIC_CACHE_DIR=CACHE_DIR,
    )
    env.pop("RESTIC_PASSWORD", None)
    return env


def restic(args, creds, out_path=None):
    cmd = [RESTIC, "-r", REPO, "--password-file", PASS_FILE,
           "--cacert", os.path.expanduser("~/lab/rustfs-lab/gen-certs/ca.pem")] + list(args)
    if out_path:
        with open(out_path, "wb") as out:
            return subprocess.run(cmd, stdout=out, stderr=subprocess.PIPE, env=restic_env(creds))
    return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=restic_env(creds))


def make_source(path, size_mb):
    os.makedirs(path, exist_ok=True)
    for i in range(4):
        with open(os.path.join(path, "daten-" + str(i) + ".bin"), "wb") as f:
            f.write(os.urandom(size_mb * MB // 4))
    return path


def snapshot_id(creds):
    proc = restic(["snapshots", "--json"], creds)
    assert proc.returncode == 0, mask(proc.stderr)
    snaps = json.loads(proc.stdout.decode())
    return snaps[-1]["short_id"] if snaps else None


def backup(creds, src, tag):
    t0 = time.monotonic()
    proc = restic(["backup", src, "--json"], creds)
    dauer = time.monotonic() - t0
    return proc.returncode, round(dauer, 2)


def main():
    global BUCKET, CACHE_DIR, REPO
    os.makedirs(LAB_DIR, exist_ok=True)
    CACHE_DIR = tempfile.mkdtemp(prefix="restic-prune-cache-")
    ts = time.strftime("%Y%m%d-%H%M%S", time.gmtime())
    root = load_root_creds()
    results = {}
    ak = None
    pname = None
    try:
        # --- (a) COMPLIANCE-Lock-Bucket ---
        BUCKET = "qual-prune-ap35-a-" + ts
        st, body = request("PUT", "/" + BUCKET, extra={"x-amz-bucket-object-lock-enabled": "true"}, creds=root)
        expect(st, 200, "a MakeBucket", body)
        xml = b"<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>COMPLIANCE</Mode><Days>1</Days></DefaultRetention></Rule></ObjectLockConfiguration>"
        st, body = request("PUT", "/" + BUCKET, query="object-lock", payload=xml, creds=root)
        expect(st, 200, "a PUT ?object-lock (DefaultRetention)", body)
        REPO = "s3:https://" + HOST + "/" + BUCKET + "/repo"
        src = make_source(os.path.join(LAB_DIR, "quelle-a"), 24)
        proc = restic(["init", "--repository-version", "2"], root)
        assert proc.returncode == 0, mask(proc.stderr)
        rc1, d1 = backup(root, src, "a")
        rc2, d2 = backup(root, src, "a")
        sid = snapshot_id(root)
        proc = restic(["forget", sid], root)
        forget_rc = proc.returncode
        proc = restic(["prune"], root)
        prune_rc = proc.returncode
        prune_out = mask(proc.stdout + proc.stderr)
        rc3, d3 = backup(root, src, "a")
        vers, markers = list_versions(root)
        results["a_compliance"] = {
            "bucket": BUCKET, "backups": [rc1, rc2], "forget_exit": forget_rc,
            "prune_exit": prune_rc, "prune_auszug": prune_out,
            "backup_danach": rc3, "versionen_gesamt": len(vers),
            "delete_marker": markers}
        print("[A] COMPLIANCE: backups " + str([rc1, rc2]) + ", forget " + str(forget_rc)
              + ", prune " + str(prune_rc) + ", backup danach " + str(rc3)
              + ", versionen " + str(len(vers)))
        print("[A] prune-Auszug: " + prune_out[:180])

        # --- (b) Policy-Bucket: per-Source-User + Prune durch Wartungsidentitaet ---
        BUCKET = "qual-prune-ap35-b-" + ts
        st, body = request("PUT", "/" + BUCKET, creds=root)
        expect(st, 200, "b MakeBucket", body)
        st, body = request("PUT", "/" + BUCKET, query="versioning",
                           payload=b"<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>",
                           creds=root)
        expect(st, 200, "b PUT ?versioning", body)
        pname = "qual-prune-appendonly-ap35"
        policy = json.dumps({"Version": "2012-10-17", "Statement": [
            {"Effect": "Allow", "Action": ["s3:GetObject", "s3:PutObject", "s3:ListBucket"],
             "Resource": ["arn:aws:s3:::" + BUCKET, "arn:aws:s3:::" + BUCKET + "/repo/*"]},
            {"Effect": "Allow", "Action": ["s3:DeleteObject", "s3:AbortMultipartUpload"],
             "Resource": ["arn:aws:s3:::" + BUCKET + "/repo/locks/*"]}]})
        st, body = request("PUT", "/rustfs/admin/v3/add-canned-policy",
                           query="name=" + pname, payload=policy.encode(), creds=root)
        expect(st, 200, "b add-canned-policy", body)
        ak = "LABP" + secrets.token_hex(5).upper()
        sk = secrets.token_hex(32)
        st, body = request("PUT", "/rustfs/admin/v3/add-user", query="accessKey=" + ak,
                           payload=json.dumps({"secretKey": sk, "status": "enabled"}).encode(),
                           creds=root)
        expect(st, 200, "b add-user", body)
        st, body = request("PUT", "/rustfs/admin/v3/set-user-or-group-policy",
                           query="policyName=" + pname + "&userOrGroup=" + ak + "&isGroup=false", creds=root)
        expect(st, 200, "b set-user-or-group-policy", body)
        user = {"AK": ak, "SK": sk}
        src = make_source(os.path.join(LAB_DIR, "quelle-b"), 24)
        REPO = "s3:https://" + HOST + "/" + BUCKET + "/repo"
        proc = restic(["init", "--repository-version", "2"], user)
        assert proc.returncode == 0, mask(proc.stderr)
        rc1, d1 = backup(user, src, "b")
        rc2, d2 = backup(user, src, "b")
        proc = restic(["snapshots", "--json"], root)
        sid = json.loads(proc.stdout.decode())[-1]["short_id"]
        proc = restic(["forget", sid], root)
        forget_rc = proc.returncode
        proc = restic(["prune"], root)
        prune_rc = proc.returncode
        prune_out = mask(proc.stdout + proc.stderr)
        vers, markers = list_versions(root)
        lifecycle = ("{\"Rules\":[{\"ID\":\"nc-expire\",\"Status\":\"Enabled\","
                     "\"Filter\":{},\"NoncurrentVersionExpiration\":{\"NoncurrentDays\":1}}]}")
        st, body = request("PUT", "/" + BUCKET, query="lifecycle",
                           payload=lifecycle.encode(), creds=root)
        lifecycle_st = st
        rc3, d3 = backup(user, src, "b")
        results["b_policy"] = {
            "bucket": BUCKET, "backups_user": [rc1, rc2], "forget_maint": forget_rc,
            "prune_maint": prune_rc, "prune_auszug": prune_out,
            "versionen_nach_prune": len(vers), "delete_marker": markers,
            "lifecycle_noncurrent": lifecycle_st, "backup_danach": rc3}
        print("[B] Policy: backups " + str([rc1, rc2]) + ", forget(maint) " + str(forget_rc)
              + ", prune(maint) " + str(prune_rc) + ", versionen " + str(len(vers))
              + ", lifecycle-noncurrent " + str(lifecycle_st))

        with open(os.path.join(LAB_DIR, "summary.json"), "w") as f:
            json.dump(results, f, indent=2)
        print("[done] summary.json geschrieben")
    finally:
        try:
            if ak:
                request("DELETE", "/rustfs/admin/v3/remove-user", query="accessKey=" + ak, creds=root)
            if pname:
                request("DELETE", "/rustfs/admin/v3/remove-canned-policy", query="name=" + pname, creds=root)
            print("[C] Cleanup: User/Policy entfernt; COMPLIANCE-Bucket (a) bis zum "
                  "Retentionsablauf bewusst; Policy-Bucket (b) Reste dokumentiert")
        except Exception as exc:
            print("[C] Cleanup unvollstaendig: " + str(exc))


if __name__ == "__main__":
    main()
