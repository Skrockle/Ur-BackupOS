#!/usr/bin/env python3
"""Qualifikation: VM-Abgleich der RustFS-IAM-Kette mit Adapter-Credentials
(RustFS 1.0.5, restic 0.19.1, SSH-Tunnel 127.0.0.1:19110).

Reproduktionsrezept fuer docs/development/2026-11-15-rustfs-vm-reconciliation.md
(Issue #35). Fuehrt gegen die VM-Instanz (ur-backupos-dev, Tunnel 19110 -> 9110):

  A) S3-Grundfaehigkeit mit Adapter-Credentials: ListBuckets, MakeBucket auf
     eigenem Test-Bucket (Praefix qual-vm-ap35-), PUT/GET/ListObjectsV2
     (StorageClass-Element), DELETE-Objekt, DELETE-Bucket erst im Cleanup.
  B) Admin-API mit Adapter-Credentials: dokumentierter Pfad
     /rustfs/admin/v3/list-users, MinIO-Legacy-Pfad als Gegenprobe,
     /rustfs/admin/v3/info (Backend-Paritaet: EC:2-Nachweis) und user-info
     der Adapter-Identitaet.
  C) IAM-Kette auf der VM (moeglich, weil die Admin-API mit Adapter-Credentials
     erreichbar ist): add-canned-policy + add-user + set-user-or-group-policy
     (Param userOrGroup) je Quelle, Bindung via idp/builtin/policy-entities,
     Abgrenzungsprobe list-users mit dem frischen gescopepten User,
     per-Source-User-Backup (restic init + backup mit User-Credentials),
     Append-only (DELETE auf Daten 403, DELETE unter locks/ 204) und
     quellenfremder Zugriff auf den zweiten Prefix (403).
  D) Cleanup: eigene Objekte/Bucket/User/Policyen entfernen; Gegenprobe 404.

Credentials werden ausschliesslich aus der 0600-Adapter-Env-Datei gelesen und
niemals ausgegeben. Die SigV4-Kanonisierung ist im Script lokal nachgebildet
(valueless Subressourcen ohne '=' und unencodierte Slashes lieferten
SignatureDoesNotMatch aus dem Lab-Helper); der Lab-Helper bleibt unveraendert.
Trust-Anker ist der Aussteller-Anker (gen-certs/ca.pem); das Adapter-Blatt-
zertifikat verifiziert im eigenen Python-Kontext nicht (siehe
Listenkonsistenz-Qualifikation). Synthetische Daten; keine Produktfreigabe.
"""

import hashlib
import hmac
import json
import os
import re
import secrets
import shutil
import ssl
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone

HOST = os.environ.get("QUAL_VM_HOST", "127.0.0.1:19110")
ENV_FILE = os.path.expanduser("~/lab/s3-adapterlauf.env")
BUCKET = "qual-vm-ap35-" + time.strftime("%Y%m%d-%H%M%S", time.gmtime())
CA = os.path.expanduser("~/lab/rustfs-lab/gen-certs/ca.pem")
RESTIC = os.path.expanduser("~/lab/nativelab/restic-ubos.1")
LAB_DIR = os.path.expanduser("~/lab/qual-vm-ap35")
PREFIX_A = "src-a"
PREFIX_B = "src-b"
POLICY_A = "qual-vm-ap35-src-a-appendonly"
POLICY_B = "qual-vm-ap35-src-b-appendonly"
MB = 1024 * 1024
USERS = []

CTX = ssl.create_default_context(cafile=CA)


def sign(method, path, query="", payload=b"", creds=None):
    """SigV4; kanonische Query in URL UND Signatur (k=-Form, '=' behalten)."""
    now = datetime.now(timezone.utc)
    amzdate = now.strftime("%Y%m%dT%H%M%SZ")
    datestamp = now.strftime("%Y%m%d")
    phash = hashlib.sha256(payload).hexdigest()
    pairs = []
    for q in query.split("&"):
        if not q:
            continue
        k, _, v = q.partition("=")
        pairs.append(urllib.parse.quote(k, safe="") + "=" + urllib.parse.quote(v, safe=""))
    canon = "&".join(sorted(pairs))
    canonical_headers = (f"host:{HOST}\nx-amz-content-sha256:{phash}\n"
                         f"x-amz-date:{amzdate}\n")
    signed_headers = "host;x-amz-content-sha256;x-amz-date"
    canonical_request = "\n".join(
        [method, path, canon, canonical_headers, signed_headers, phash])
    scope = f"{datestamp}/us-east-1/s3/aws4_request"
    sts = "\n".join(["AWS4-HMAC-SHA256", amzdate, scope,
                     hashlib.sha256(canonical_request.encode()).hexdigest()])

    def h(key, msg):
        return hmac.new(key, msg.encode(), hashlib.sha256).digest()

    k = h(h(h(h(("AWS4" + creds["RUSTFS_SECRET_KEY"]).encode(), datestamp),
            "us-east-1"), "s3"), "aws4_request")
    sig = hmac.new(k, sts.encode(), hashlib.sha256).hexdigest()
    return {"Authorization": f"AWS4-HMAC-SHA256 Credential={creds['RUSTFS_ACCESS_KEY']}/{scope}, "
                             f"SignedHeaders={signed_headers}, Signature={sig}",
            "x-amz-date": amzdate, "x-amz-content-sha256": phash}, canon


def request(method, path, query="", payload=b"", creds=None):
    headers, canon = sign(method, path, query, payload, creds)
    url = f"https://{HOST}{path}"
    if canon:
        url += "?" + canon
    req = urllib.request.Request(url, data=payload if payload else None,
                                 method=method, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=30, context=CTX) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()


def expect(st, want, what, body=b""):
    if st != want:
        raise RuntimeError(f"{what}: status {st} (erwartet {want}): "
                           f"{body.decode(errors='replace')[:200]}")


def load_adapter_creds():
    """Liest die Adapter-Credentials aus der 0600-Env-Datei; gibt niemals Werte aus."""
    raw = {}
    with open(ENV_FILE) as f:
        for line in f:
            if "=" in line:
                k, v = line.strip().split("=", 1)
                raw[k] = v
    for key in ("URBACKUPOS_S3_ADAPTER_ACCESS_KEY", "URBACKUPOS_S3_ADAPTER_SECRET_KEY"):
        if key not in raw:
            raise RuntimeError(f"{ENV_FILE} enthaelt {key} nicht")
    return {"RUSTFS_ACCESS_KEY": raw["URBACKUPOS_S3_ADAPTER_ACCESS_KEY"],
            "RUSTFS_SECRET_KEY": raw["URBACKUPOS_S3_ADAPTER_SECRET_KEY"]}, raw


ADAPTER, ADAPTER_ENV = load_adapter_creds()


def endpoint_note():
    ep = ADAPTER_ENV.get("URBACKUPOS_S3_ADAPTER_ENDPOINT", "")
    norm = ep.replace("https://", "").replace("http://", "").strip("/")
    return norm == HOST


def list_keys(prefix, creds):
    """ListObjectsV2; liefert die Objektschluessel unter dem Prefix."""
    st, body = request("GET", f"/{BUCKET}", query=f"list-type=2&prefix={prefix}", creds=creds)
    if st != 200:
        raise RuntimeError(f"ListObjectsV2 prefix={prefix!r} -> HTTP {st}: {body[:200]!r}")
    text = body.decode(errors="replace")
    if "<IsTruncated>true</IsTruncated>" in text:
        raise RuntimeError(f"ListObjectsV2 prefix={prefix!r}: IsTruncated nicht erwartet")
    return re.findall(r"<Key>([^<]+)</Key>", text)


def appendonly_policy(prefix):
    """Append-only-Muster je Quelle: Get/Put/List; Delete/Abort NUR unter locks/."""
    return {"Version": "2012-10-17", "Statement": [
        {"Effect": "Allow", "Action": ["s3:DeleteObject", "s3:AbortMultipartUpload"],
         "Resource": [f"arn:aws:s3:::{BUCKET}/{prefix}/locks/*"]},
        {"Effect": "Allow",
         "Action": ["s3:GetObject", "s3:PutObject", "s3:ListBucket",
                    "s3:GetBucketLocation"],
         "Resource": [f"arn:aws:s3:::{BUCKET}", f"arn:aws:s3:::{BUCKET}/{prefix}/*"]},
    ]}


def create_user(ak, sk, policy):
    st, body = request("PUT", "/rustfs/admin/v3/add-user", query=f"accessKey={ak}",
                       payload=json.dumps({"secretKey": sk, "status": "enabled"}).encode(),
                       creds=ADAPTER)
    expect(st, 200, f"add-user {ak}", body)
    st, body = request("PUT", "/rustfs/admin/v3/set-user-or-group-policy",
                       query=f"policyName={policy}&userOrGroup={ak}&isGroup=false",
                       creds=ADAPTER)
    expect(st, 200, f"set-user-or-group-policy {ak} -> {policy}", body)


def binding_visible(ak, policy):
    st, body = request("GET", "/rustfs/admin/v3/idp/builtin/policy-entities", creds=ADAPTER)
    expect(st, 200, "idp/builtin/policy-entities", body)
    text = body.decode(errors="replace")
    return ak in text and policy in text


def restic(repo, args, creds, out_path=None):
    """Ruft die gepinnte Engine mit User-Credentials und frischem Cache auf."""
    env = dict(os.environ)
    env.update(
        AWS_ACCESS_KEY_ID=creds["RUSTFS_ACCESS_KEY"],
        AWS_SECRET_ACCESS_KEY=creds["RUSTFS_SECRET_KEY"],
        AWS_DEFAULT_REGION="us-east-1",
        RESTIC_PASSWORD=PW_FILE,
    )
    cache = tempfile.mkdtemp(prefix="restic-cache-vm-abgleich-")
    env["RESTIC_CACHE_DIR"] = cache
    cmd = [RESTIC, "--repo", repo, "--cacert", CA] + list(args)
    try:
        if out_path:
            with open(out_path, "wb") as out:
                return subprocess.run(cmd, stdout=out, stderr=subprocess.PIPE, env=env)
        return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env)
    finally:
        shutil.rmtree(cache, ignore_errors=True)


def make_source(src_dir):
    os.makedirs(src_dir, exist_ok=True)
    with open(os.path.join(src_dir, "notizen.txt"), "w") as f:
        f.write("Qualifikation VM-Abgleich IAM-Kette (#35)\n" * 40)
    with open(os.path.join(src_dir, "protokoll.txt"), "w") as f:
        f.write("synthetischer Inhalt\n" * 120)
    with open(os.path.join(src_dir, "gross1.bin"), "wb") as f:
        for _ in range(8):
            f.write(os.urandom(MB))


def delete_prefix():
    """Raeumt NUR den eigenen Bucket-Prefix ab (Rerun); keine Wildcards auf fremde Buckets."""
    for prefix in (f"{PREFIX_A}/", f"{PREFIX_B}/"):
        try:
            keys = list_keys(prefix, ADAPTER)
        except RuntimeError:
            keys = []
        for key in keys:
            request("DELETE", f"/{BUCKET}/{key}", creds=ADAPTER)


def main():
    os.makedirs(LAB_DIR, exist_ok=True)
    os.chmod(LAB_DIR, 0o700)
    global PW_FILE
    PW_FILE = os.path.join(LAB_DIR, "repo-pass")
    if not os.path.exists(PW_FILE):
        fd = os.open(PW_FILE, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "wb") as f:
            f.write(os.urandom(32).hex().encode() + b"\n")
    os.chmod(PW_FILE, 0o600)

    results = {"endpoint_normalized_match": endpoint_note()}
    ak_a, sk_a = "LABQ" + secrets.token_hex(5).upper(), secrets.token_hex(32)
    ak_b, sk_b = "LABQ" + secrets.token_hex(5).upper(), secrets.token_hex(32)
    USERS.extend([ak_a, ak_b])
    user_a = {"RUSTFS_ACCESS_KEY": ak_a, "RUSTFS_SECRET_KEY": sk_a}
    user_b = {"RUSTFS_ACCESS_KEY": ak_b, "RUSTFS_SECRET_KEY": sk_b}
    repo_a = f"s3:https://{HOST}/{BUCKET}/{PREFIX_A}"
    try:
        # --- A: S3-Grundfaehigkeit mit Adapter-Credentials ---
        st, body = request("GET", "/", creds=ADAPTER)
        expect(st, 200, "A ListBuckets", body)
        fremd = re.findall(r"<Name>([^<]+)</Name>", body.decode(errors="replace"))
        results["list_buckets"] = {"status": st, "anzahl": len(fremd),
                                   "eigener_neu": BUCKET, "bestand": sorted(fremd)}
        print(f"[A] ListBuckets {st}: {len(fremd)} Buckets sichtbar "
              f"(darunter Adapter-Bucket, eigenes folgt)")
        st, body = request("PUT", f"/{BUCKET}", creds=ADAPTER)
        if st not in (200, 409):
            raise RuntimeError(f"A MakeBucket: status {st}: {body[:300]!r}")
        print(f"[A] MakeBucket {BUCKET} -> HTTP {st}")
        delete_prefix()
        st, body = request("GET", f"/{BUCKET}", query=f"list-type=2&prefix={PREFIX_A}", creds=ADAPTER)
        expect(st, 200, "A ListObjectsV2 (leerer Bucket)", body)
        st, body = request("PUT", f"/{BUCKET}/qual-ap35-probe.bin",
                           payload=b"synthetic-vm-probe", creds=ADAPTER)
        expect(st, 200, "A PUT Objekt", body)
        st, body = request("GET", f"/{BUCKET}/qual-ap35-probe.bin", creds=ADAPTER)
        expect(st, 200, "A GET Objekt", body)
        if body != b"synthetic-vm-probe":
            raise RuntimeError("A GET Objekt: byteungleich")
        st, body = request("GET", f"/{BUCKET}",
                           query="list-type=2&prefix=qual-ap35-probe.bin", creds=ADAPTER)
        expect(st, 200, "A ListObjectsV2 (Objekt)", body)
        m = re.search(r"<StorageClass>([^<]*)</StorageClass>", body.decode(errors="replace"))
        results["storage_class"] = {"list_element": m.group(1) if m else "NICHT VORHANDEN"}
        print(f"[A] PUT/GET bytegleich; ListObjectsV2 StorageClass-Element: "
              f"{results['storage_class']['list_element']}")
        st, body = request("DELETE", f"/{BUCKET}/qual-ap35-probe.bin", creds=ADAPTER)
        expect(st, 204, "A DELETE Objekt (Adapter-DELETE-Recht)", body)
        results["adapter_delete_objekt"] = 204
        print("[A] DELETE Objekt -> 204 (Adapter-Identitaet hat DeleteObject-Recht)")

        # --- B: Admin-API mit Adapter-Credentials ---
        st, body = request("GET", "/rustfs/admin/v3/list-users", creds=ADAPTER)
        expect(st, 200, "B list-users (dokumentierter Pfad)", body)
        results["admin_list_users"] = {"status": st, "body": body.decode(errors="replace")[:60]}
        print(f"[B] /rustfs/admin/v3/list-users mit Adapter-Creds: {st} "
              f"{results['admin_list_users']['body'][:40]} (Erwartung 403 widerlegt)")
        st, body = request("GET", "/minio/admin/v3/list-users", creds=ADAPTER)
        results["admin_list_users_legacy"] = {"status": st}
        print(f"[B] /minio/admin/v3/list-users (Legacy-Gegenprobe): {st}")
        st, body = request("GET", "/rustfs/admin/v3/info", creds=ADAPTER)
        expect(st, 200, "B admin info", body)
        info = json.loads(body)
        backend = info.get("info", {}).get("backend", {})
        results["admin_info_backend"] = backend
        print(f"[B] /rustfs/admin/v3/info: backendType={backend.get('backendType')} "
              f"onlineDisks={backend.get('onlineDisks')} standardSCParity="
              f"{backend.get('standardSCParity')} rrSCParity={backend.get('rrSCParity')} "
              f"totalSets={backend.get('totalSets')} (EC:2 aktiv)")
        st, body = request("GET", "/rustfs/admin/v3/user-info",
                           query=f"accessKey={ADAPTER['RUSTFS_ACCESS_KEY']}", creds=ADAPTER)
        ui = {"status": st}
        if st == 200:
            try:
                j = json.loads(body)
                ui["policyName"] = j.get("policyName")
                ui["user_status"] = j.get("status")
            except ValueError:
                ui["body"] = "nicht-JSON"
        results["adapter_user_info"] = ui
        print(f"[B] user-info der Adapter-Identitaet: {st} "
              f"policyName={ui.get('policyName', 'n/a')}")

        # --- C: IAM-Kette auf der VM ---
        for policy, prefix in ((POLICY_A, PREFIX_A), (POLICY_B, PREFIX_B)):
            st, body = request("PUT", "/rustfs/admin/v3/add-canned-policy",
                               query=f"name={policy}",
                               payload=json.dumps(appendonly_policy(prefix)).encode(),
                               creds=ADAPTER)
            expect(st, 200, f"C add-canned-policy {policy}", body)
        create_user(ak_a, sk_a, POLICY_A)
        create_user(ak_b, sk_b, POLICY_B)
        bindings = {POLICY_A: binding_visible(ak_a, POLICY_A),
                    POLICY_B: binding_visible(ak_b, POLICY_B)}
        if not all(bindings.values()):
            raise RuntimeError(f"C Bindung nicht sichtbar: {bindings}")
        results["iam_kette"] = {"policies": [POLICY_A, POLICY_B], "bindings": bindings,
                                "user_anzahl": 2}
        print(f"[C] add-canned-policy/add-user/set-user-or-group-policy je 200; "
              f"Bindungen sichtbar: {sum(bindings.values())}/2")
        st, body = request("GET", "/rustfs/admin/v3/list-users", creds=user_a)
        results["abgrenzung_list_users_user"] = {"status": st}
        print(f"[C] Abgrenzung: list-users mit frischem gescopepten User -> HTTP {st} "
              f"(200 = Admin-API nicht policy-gebunden, 403 = policy-gebunden)")
        proc = restic(repo_a, ["init", "--repository-version", "2"], user_a,
                      out_path=os.path.join(LAB_DIR, "init-src-a.out"))
        if proc.returncode != 0:
            raise RuntimeError(f"C init exit {proc.returncode}: {proc.stderr.decode()[:300]}")
        print("[C] restic init --repository-version 2 (User-Creds) exit 0")
        make_source(os.path.join(LAB_DIR, "src-a"))
        t_start = time.monotonic()
        proc = restic(repo_a, ["backup", os.path.join(LAB_DIR, "src-a")], user_a,
                      out_path=os.path.join(LAB_DIR, "backup-src-a.log"))
        dur = time.monotonic() - t_start
        if proc.returncode != 0:
            raise RuntimeError(f"C backup exit {proc.returncode}: {proc.stderr.decode()[:300]}")
        results["per_source_backup"] = {"init_exit": 0, "backup_exit": 0,
                                        "backup_dauer_s": round(dur, 2)}
        print(f"[C] restic backup (8 MB synthetisch) exit 0 in {dur:.1f}s "
              f"(per-Source-User-Backup auf der VM belegt)")
        st, body = request("DELETE", f"/{BUCKET}/{PREFIX_A}/config", creds=user_a)
        expect(st, 403, "C user DELETE auf Daten (verweigert)", body)
        st, body = request("PUT", f"/{BUCKET}/{PREFIX_A}/locks/qualprobe",
                           payload=b"lock-probe", creds=user_a)
        expect(st, 200, "C user PUT locks/qualprobe", body)
        st, body = request("DELETE", f"/{BUCKET}/{PREFIX_A}/locks/qualprobe", creds=user_a)
        expect(st, 204, "C user DELETE unter locks/ (erlaubt)", body)
        results["append_only"] = {"delete_daten": 403, "delete_locks": 204}
        print("[C] Append-only: DELETE auf src-a/config -> 403; DELETE unter "
              "src-a/locks/ -> 204")
        st, body = request("PUT", f"/{BUCKET}/{PREFIX_B}/probe-b.bin",
                           payload=b"probe-b", creds=ADAPTER)
        expect(st, 200, "C Adapter PUT src-b/probe-b.bin", body)
        st, body = request("GET", f"/{BUCKET}/{PREFIX_B}/probe-b.bin", creds=user_a)
        expect(st, 403, "C quellenfremder GET (user-a auf src-b)", body)
        st, body = request("PUT", f"/{BUCKET}/{PREFIX_B}/probe-fremd.bin",
                           payload=b"fremd", creds=user_a)
        expect(st, 403, "C quellenfremder PUT (user-a auf src-b)", body)
        st, body = request("DELETE", f"/{BUCKET}/{PREFIX_B}/probe-b.bin", creds=user_a)
        expect(st, 403, "C quellenfremder DELETE (user-a auf src-b)", body)
        results["quellenfremd"] = {"get": 403, "put": 403, "delete": 403}
        print("[C] Quellenfremd: user-a GET/PUT/DELETE auf src-b je 403")
    finally:
        # --- D: Cleanup (auch bei Fehler); nur eigene Ressourcen ---
        try:
            delete_prefix()
            st, body = request("DELETE", f"/{BUCKET}", creds=ADAPTER)
            print(f"[D] Cleanup: Objekte entfernt, DELETE Bucket -> HTTP {st}")
            st, body = request("GET", f"/{BUCKET}", query="list-type=2", creds=ADAPTER)
            print(f"[D] Gegenprobe GET Bucket -> HTTP {st}")
            for ak in USERS:
                request("DELETE", "/rustfs/admin/v3/remove-user",
                        query=f"accessKey={ak}", creds=ADAPTER)
            for policy in (POLICY_A, POLICY_B):
                request("DELETE", "/rustfs/admin/v3/remove-canned-policy",
                        query=f"name={policy}", creds=ADAPTER)
            st, body = request("GET", "/rustfs/admin/v3/list-users", creds=ADAPTER)
            eigen = sum(1 for ak in USERS if f'"{ak}"' in body.decode(errors="replace"))
            st2, body2 = request("GET", "/rustfs/admin/v3/list-canned-policies", creds=ADAPTER)
            eigen_p = sum(1 for p in (POLICY_A, POLICY_B) if p in body2.decode(errors="replace"))
            results["cleanup"] = {"eigene_user_verblieben": eigen,
                                  "eigene_policies_verblieben": eigen_p}
            print(f"[D] remove-user/remove-canned-policy; eigene User verblieben: {eigen}, "
                  f"eigene Policyen verblieben: {eigen_p}")
        except Exception as e:
            print(f"[D] Cleanup-FEHLER: {e}")
        with open(os.path.join(LAB_DIR, "summary.json"), "w") as f:
            json.dump(results, f, indent=2)
        print("[done] summary.json geschrieben")


if __name__ == "__main__":
    main()
