#!/usr/bin/env python3
"""Qualifikation: RustFS-1.0.5-IAM-User-Verwaltung und per-User Append-only.

Reproduktionsrezept fuer docs/development/2026-11-15-rustfs-iam-qualification.md
(Issue #35). Fuehrt gegen eine gepinnte RustFS-1.0.5-Instanz (Default
127.0.0.1:9100, Override RUSTFS_IAM_HOST):

  A) dokumentierten Admin-Pfad /rustfs/admin/v3/list-users pruefen (200) und
     den MinIO-Legacy-Pfad /minio/admin/v3/list-users als Gegenprobe notieren.
  B) canned Policy anlegen (Get/Put/List; DeleteObject NUR unter locks/), User
     anlegen und die Policy ueber set-user-or-group-policy (Param userOrGroup)
     binden; Bindung via idp/builtin/policy-entities lesen.
  C) Wirksamkeit mit den User-Credentials: GET/PUT/ListBucket (200) und
     DELETE auf Daten (403) sowie DELETE unter locks/ (204) nachweisen.
  D) add-user mit policy-Koerperfeld: wird angenommen, wirkt aber nicht
     (User ohne Bindung bleibt ohne Zugriff) -> Gegenprobe.
  E) Cleanup: Objekte/Bucket/User/Policy entfernen; list-users wieder leer.

Credentials werden ausschliesslich aus der 0600-Lab-Env-Datei gelesen und
niemals ausgegeben. Lab-Artefakte liegen unter ~/lab/qual-rustfs-iam/.
Synthetische Daten; keine Produktfreigabe.
"""

import json
import os
import re
import secrets
import sys

sys.path.insert(0, os.path.expanduser("~/lab/rustfs-lab"))
import sigv4  # noqa: E402  (Lab-Helper, Signatur fuer MinIO-kompatible S3-API)

HOST = os.environ.get("RUSTFS_IAM_HOST", "127.0.0.1:9100")
CREDS_FILE = os.environ.get(
    "RUSTFS_IAM_CREDS", os.path.expanduser("~/lab/rustfs-lab/rustfs.env"))
BUCKET = os.environ.get("RUSTFS_IAM_BUCKET", "qual-iam-ap35")
POLICY = "qual-iam-appendonly-ap35"
LAB_DIR = os.path.expanduser("~/lab/qual-rustfs-iam")


def request(method, path, query="", payload=b"", creds=None):
    return sigv4.request(method, path, query, payload, creds=creds, host=HOST, tls=True)


def expect(st, want, what, body=b""):
    if st != want:
        raise RuntimeError(
            f"{what}: status {st} (erwartet {want}): {body.decode(errors='replace')[:200]}")


def load_root_creds():
    creds = {}
    with open(CREDS_FILE) as f:
        for line in f:
            if "=" in line:
                k, v = line.strip().split("=", 1)
                creds[k] = v
    if "RUSTFS_ACCESS_KEY" not in creds or "RUSTFS_SECRET_KEY" not in creds:
        raise RuntimeError(f"{CREDS_FILE} enthaelt keine RUSTFS_ACCESS_KEY/SECRET_KEY")
    return creds


def mask(body):
    s = body.decode(errors="replace")
    return re.sub(r'(["\']?secret[Kk]ey["\']?\s*[:=]\s*["\']?)[^"\',}\s]+', r"\1***", s)


def cleanup(root, ak):
    for obj in ("data1.bin", "data2.bin", "locks/lockobj1"):
        request("DELETE", f"/{BUCKET}/{obj}", creds=root)
    request("DELETE", f"/{BUCKET}", creds=root)
    request("DELETE", "/rustfs/admin/v3/remove-user", query=f"accessKey={ak}", creds=root)
    request("DELETE", "/rustfs/admin/v3/remove-canned-policy",
            query=f"name={POLICY}", creds=root)


def main():
    os.makedirs(LAB_DIR, exist_ok=True)
    root = load_root_creds()
    ak = "LABQ" + secrets.token_hex(5).upper()
    sk = secrets.token_hex(32)
    user = {"RUSTFS_ACCESS_KEY": ak, "RUSTFS_SECRET_KEY": sk}
    results = {}
    try:
        # --- A: dokumentierter vs. Legacy-Pfad ---
        st, body = request("GET", "/rustfs/admin/v3/list-users", creds=root)
        expect(st, 200, "A list-users (dokumentierter Pfad)", body)
        results["dokumentierter_pfad"] = {"status": st, "body": mask(body)}
        print(f"[A] /rustfs/admin/v3/list-users: {st} {mask(body)[:60]}")
        st, body = request("GET", "/minio/admin/v3/list-users", creds=root)
        results["legacy_pfad"] = {"status": st}
        print(f"[A] /minio/admin/v3/list-users (Legacy-Gegenprobe): {st}")

        # --- B: Policy, User, Bindung ---
        policy_doc = {"Version": "2012-10-17", "Statement": [
            {"Effect": "Allow",
             "Action": ["s3:GetObject", "s3:PutObject", "s3:ListBucket",
                        "s3:DeleteObject", "s3:AbortMultipartUpload"],
             "Resource": [f"arn:aws:s3:::{BUCKET}/locks/*"]},
            {"Effect": "Allow",
             "Action": ["s3:GetObject", "s3:PutObject", "s3:ListBucket"],
             "Resource": [f"arn:aws:s3:::{BUCKET}", f"arn:aws:s3:::{BUCKET}/*"]}]}
        st, body = request("PUT", "/rustfs/admin/v3/add-canned-policy",
                           query=f"name={POLICY}", payload=json.dumps(policy_doc).encode(),
                           creds=root)
        expect(st, 200, "B add-canned-policy", body)
        st, body = request("PUT", "/rustfs/admin/v3/add-user", query=f"accessKey={ak}",
                           payload=json.dumps({"secretKey": sk, "status": "enabled"}).encode(),
                           creds=root)
        expect(st, 200, "B add-user", body)
        st, body = request("PUT", "/rustfs/admin/v3/set-user-or-group-policy",
                           query=f"policyName={POLICY}&userOrGroup={ak}&isGroup=false",
                           creds=root)
        expect(st, 200, "B set-user-or-group-policy", body)
        st, body = request("GET", "/rustfs/admin/v3/idp/builtin/policy-entities", creds=root)
        expect(st, 200, "B policy-entities", body)
        ent = body.decode(errors="replace")
        bound = ak in ent and POLICY in ent
        expect(200 if bound else 500, 200, "B Bindung in policy-entities sichtbar",
               f"ak={ak} policy={POLICY}".encode())
        results["bindung"] = {"policy_entities": mask(body)}
        print(f"[B] Policy gebunden, Bindung sichtbar: {bound}")

        # --- C: Wirksamkeit mit User-Credentials ---
        st, body = request("PUT", f"/{BUCKET}", creds=root)
        if st not in (200, 409):
            raise RuntimeError(f"C MakeBucket: status {st}")
        request("DELETE", f"/{BUCKET}", creds=root)
        st, body = request("PUT", f"/{BUCKET}", creds=root)
        expect(st, 200, "C MakeBucket", body)
        st, body = request("PUT", f"/{BUCKET}/data1.bin", payload=b"payload-A", creds=root)
        expect(st, 200, "C root PUT data1.bin", body)
        st, body = request("PUT", f"/{BUCKET}/locks/lockobj1", payload=b"lock", creds=root)
        expect(st, 200, "C root PUT locks/lockobj1", body)
        st, body = request("GET", f"/{BUCKET}/data1.bin", creds=user)
        expect(st, 200, "C user GET (erlaubt)", body)
        st, body = request("PUT", f"/{BUCKET}/data2.bin", payload=b"payload-B", creds=user)
        expect(st, 200, "C user PUT (erlaubt)", body)
        st, body = request("GET", f"/{BUCKET}", creds=user)
        expect(st, 200, "C user ListBucket (erlaubt)", body)
        st, body = request("DELETE", f"/{BUCKET}/data1.bin", creds=user)
        expect(st, 403, "C user DELETE auf Daten (verweigert)", body)
        st, body = request("DELETE", f"/{BUCKET}/locks/lockobj1", creds=user)
        expect(st, 204, "C user DELETE unter locks/ (erlaubt)", body)
        results["wirksamkeit"] = {
            "get": 200, "put": 200, "list_bucket": 200,
            "delete_daten": 403, "delete_locks": 204,
        }
        print("[C] user GET/PUT/ListBucket=200, DELETE Daten=403, DELETE locks/=204")

        # --- D: add-user policy-Koerperfeld wirkt nicht ---
        ak2 = "LABQ" + secrets.token_hex(5).upper()
        sk2 = secrets.token_hex(32)
        user2 = {"RUSTFS_ACCESS_KEY": ak2, "RUSTFS_SECRET_KEY": sk2}
        try:
            st, body = request("PUT", "/rustfs/admin/v3/add-user", query=f"accessKey={ak2}",
                               payload=json.dumps({"secretKey": sk2, "status": "enabled",
                                                   "policy": POLICY}).encode(), creds=root)
            expect(st, 200, "D add-user mit policy-Feld", body)
            st, body = request("GET", f"/{BUCKET}/data1.bin", creds=user2)
            expect(st, 403, "D user2 ohne Bindung bleibt ohne Zugriff", body)
            results["policy_koerperfeld"] = {"angenommen": 200, "wirksam": False}
            print("[D] add-user policy-Feld: angenommen (200), aber ohne Wirkung "
                  "(user2 GET=403)")
        finally:
            request("DELETE", "/rustfs/admin/v3/remove-user", query=f"accessKey={ak2}",
                    creds=root)

        with open(os.path.join(LAB_DIR, "summary.json"), "w") as f:
            json.dump(results, f, indent=2)
        print("[done] summary.json geschrieben")
    finally:
        # --- E: Cleanup ---
        cleanup(root, ak)
        st, body = request("GET", "/rustfs/admin/v3/list-users", creds=root)
        print(f"[E] Cleanup: list-users {st} {mask(body)[:60]}")


if __name__ == "__main__":
    main()
