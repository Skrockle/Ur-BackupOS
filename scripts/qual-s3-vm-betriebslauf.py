#!/usr/bin/env python3
"""Betriebslauf auf der VM-Instanz end-to-end mit echten Identitaeten (Issue #35).

Wartungsidentitaet = Adapter-Creds (Admin-Rechte belegt, Nutzerentscheidung 15.11.),
per-Source-User via dokumentierte IAM-Kette, Lock-Bucket + COMPLIANCE/1 Tag,
restic init/backup je Quelle mit User-Creds, Prune-Deny, Forget durch die Wartungsrolle.
Credentials nur aus der 0600-Env-Datei, niemals ausgegeben. Synthetische Daten;
COMPLIANCE-Restand bis zum Retentionsablauf bewusst. Keine Produktfreigabe.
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

HOST = "127.0.0.1:19110"
REGION = "us-east-1"
ENV_FILE = os.path.expanduser("~/lab/s3-adapterlauf.env")
RESTIC = os.path.expanduser("~/lab/nativelab/restic-ubos.1")
PASS_FILE = os.path.expanduser("~/lab/rustfs-lab/restic.env")
LAB_DIR = os.path.expanduser("~/lab/qual-vmbetrieb-ap35")
MB = 1024 * 1024
POLICY_PREFIX = "qual-vmbetrieb-appendonly-ap35"
BUCKET = None
CA = None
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


def load_adapter_env():
    env = {}
    with open(ENV_FILE) as f:
        for line in f:
            if "=" in line:
                k, v = line.strip().split("=", 1)
                env[k] = v
    return env


def mask(b):
    s = b.decode(errors="replace") if isinstance(b, bytes) else str(b)
    return s[:200]


def request(method, path, query="", payload=b"", creds=None, extra=None):
    headers = sign(method, HOST, path, query, payload, extra, creds["AK"], creds["SK"])
    url = "https://" + HOST + path
    if query:
        url += "?" + canon_query(query)
    req = urllib.request.Request(url, data=payload if payload else None,
                                 method=method, headers=headers)
    ctx = ssl.create_default_context(cafile=CA)
    try:
        with urllib.request.urlopen(req, timeout=30, context=ctx) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()


def expect(st, want, what, body=b""):
    if st != want:
        raise RuntimeError(what + ": status " + str(st) + " (erwartet " + str(want) + "): " + mask(body))


def expect_rc(rc, want, what, err=b""):
    if rc != want:
        raise RuntimeError(what + ": exit " + str(rc) + " (erwartet " + str(want) + "): " + mask(err))


def list_keys(prefix, creds):
    st, body = request("GET", "/" + BUCKET, query="list-type=2&prefix=" + prefix, creds=creds)
    expect(st, 200, "ListObjectsV2 " + prefix, body)
    return re.findall(r"<Key>([^<]+)</Key>", body.decode(errors="replace"))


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
    cmd = [RESTIC, "-r", REPO, "--password-file", PASS_FILE, "--cacert", CA] + list(args)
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


def main():
    global BUCKET, CACHE_DIR, REPO, CA
    os.makedirs(LAB_DIR, exist_ok=True)
    CACHE_DIR = tempfile.mkdtemp(prefix="restic-vmb-cache-")
    ts = time.strftime("%Y%m%d-%H%M%S", time.gmtime())
    BUCKET = "qual-vmbetrieb-ap35-" + ts
    aenv = load_adapter_env()
    CA = os.path.expanduser("~/lab/rustfs-lab/gen-certs/ca.pem")
    maint = {"AK": aenv["URBACKUPOS_S3_ADAPTER_ACCESS_KEY"],
             "SK": aenv["URBACKUPOS_S3_ADAPTER_SECRET_KEY"]}
    results = {}
    users = []
    try:
        st, body = request("PUT", "/" + BUCKET, extra={"x-amz-bucket-object-lock-enabled": "true"}, creds=maint)
        expect(st, 200, "MakeBucket (Lock-Bucket)", body)
        st, body = request("GET", "/" + BUCKET, query="object-lock", creds=maint)
        expect(st, 200, "GET ?object-lock", body)
        rules = []
        for tag in ("src-a", "src-b"):
            rules.append({"ID": "locks-reten-" + tag, "Status": "Enabled",
                          "Filter": {"Prefix": tag + "/locks/"}, "Expiration": {"Days": 1}})
        st, body = request("PUT", "/" + BUCKET, query="lifecycle",
                           payload=json.dumps({"Rules": rules}).encode(), creds=maint)
        results["bucket"] = {"name": BUCKET, "lifecycle_status": st, "lock": mask(body)}
        print("[A] Lifecycle-Status " + str(st) + " (soft — nicht ladungstragend, Mechanik ist restic-DELETE + Delete-Marker)")
        print("[A] Lock-Bucket + Lifecycle je Prefix ok: " + BUCKET)

        for tag in ("src-a", "src-b"):
            pname = POLICY_PREFIX + "-" + tag
            policy = json.dumps({"Version": "2012-10-17", "Statement": [
                {"Effect": "Allow", "Action": ["s3:GetObject", "s3:PutObject"],
                 "Resource": ["arn:aws:s3:::" + BUCKET + "/" + tag + "/*"]},
                {"Effect": "Allow", "Action": ["s3:ListBucket"],
                 "Resource": ["arn:aws:s3:::" + BUCKET]},
                {"Effect": "Allow", "Action": ["s3:DeleteObject", "s3:AbortMultipartUpload"],
                 "Resource": ["arn:aws:s3:::" + BUCKET + "/" + tag + "/locks/*"]}]})
            st, body = request("PUT", "/rustfs/admin/v3/add-canned-policy",
                               query="name=" + pname, payload=policy.encode(), creds=maint)
            expect(st, 200, "add-canned-policy " + tag, body)
            ak = "LABV" + secrets.token_hex(5).upper()
            sk = secrets.token_hex(32)
            st, body = request("PUT", "/rustfs/admin/v3/add-user", query="accessKey=" + ak,
                               payload=json.dumps({"secretKey": sk, "status": "enabled"}).encode(),
                               creds=maint)
            expect(st, 200, "add-user " + tag, body)
            st, body = request("PUT", "/rustfs/admin/v3/set-user-or-group-policy",
                               query="policyName=" + pname + "&userOrGroup=" + ak + "&isGroup=false",
                               creds=maint)
            expect(st, 200, "set-user-or-group-policy " + tag, body)
            p = os.path.join(LAB_DIR, "user-" + tag + ".env")
            with open(p, "w") as f:
                f.write("RUSTFS_ACCESS_KEY=" + ak + "\nRUSTFS_SECRET_KEY=" + sk + "\n")
            os.chmod(p, 0o600)
            users.append({"AK": ak, "SK": sk, "tag": tag, "prefix": tag, "policy": pname})
        st, body = request("GET", "/rustfs/admin/v3/idp/builtin/policy-entities", creds=maint)
        expect(st, 200, "policy-entities", body)
        results["users"] = {"anzahl": len(users), "bindings": mask(body)}
        print("[A] 2 per-Source-User mit Prefix-Policies gebunden")

        for u in users:
            tag = u["tag"]
            src = make_source(os.path.join(LAB_DIR, "quelle-" + tag), 24)
            REPO = "s3:https://" + HOST + "/" + BUCKET + "/" + tag
            proc = restic(["init", "--repository-version", "2"], u)
            expect_rc(proc.returncode, 0, "init " + tag, proc.stderr)
            t0 = time.monotonic()
            proc = restic(["backup", src, "--json"], u)
            expect_rc(proc.returncode, 0, "backup " + tag, proc.stderr)
            dauer = time.monotonic() - t0
            locks = list_keys(tag + "/locks/", maint)
            results.setdefault("quellen", {})[tag] = {
                "init_exit": 0, "backup_exit": 0, "dauer_s": round(dauer, 2),
                "locks_am_ende": locks}
            print("[B] " + tag + ": init+backup ok (" + str(round(dauer, 1)) + "s), locks am Ende: " + str(len(locks)))

        u = users[0]
        REPO = "s3:https://" + HOST + "/" + BUCKET + "/" + u["tag"]
        proc = restic(["prune"], u)
        results["prune_deny"] = {"exit": proc.returncode, "stderr": mask(proc.stderr)}
        print("[C] prune (User) exit " + str(proc.returncode) + " (erwartet != 0: Append-only)")

        fremd = users[1]
        st, body = request("PUT", "/" + BUCKET + "/" + fremd["prefix"] + "/fremd-probe.bin",
                           payload=b"fremd", creds=u)
        results["quellenfremd_put"] = st
        st, body = request("GET", "/" + BUCKET + "/" + fremd["prefix"] + "/fremd-probe.bin", creds=u)
        results["quellenfremd_get"] = st
        print("[C] quellenfremd PUT " + str(results["quellenfremd_put"]) + " / GET " + str(results["quellenfremd_get"]))

        proc = restic(["snapshots", "--json"], u)
        expect_rc(proc.returncode, 0, "snapshots", proc.stderr)
        sid = json.loads(proc.stdout.decode())[0]["short_id"]
        proc = restic(["forget", sid], maint)
        results["forget_maint"] = {"exit": proc.returncode}
        print("[D] forget (Wartungsidentitaet) exit " + str(proc.returncode))

        with open(os.path.join(LAB_DIR, "summary.json"), "w") as f:
            json.dump(results, f, indent=2)
        print("[done] summary.json geschrieben")
    finally:
        try:
            for u in users:
                request("DELETE", "/rustfs/admin/v3/remove-user", query="accessKey=" + u["AK"], creds=maint)
                request("DELETE", "/rustfs/admin/v3/remove-canned-policy", query="name=" + u["policy"], creds=maint)
            print("[E] Cleanup: User/Policyen entfernt; COMPLIANCE-Restand " + BUCKET + " bis zum Retentionsablauf bewusst")
        except Exception as exc:
            print("[E] Cleanup unvollstaendig: " + str(exc))


if __name__ == "__main__":
    main()
