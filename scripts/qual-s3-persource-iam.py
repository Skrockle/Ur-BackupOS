#!/usr/bin/env python3
"""Qualifikation: Getrennte Wartungsidentitaet + per-Source-User end-to-end
(RustFS 1.0.5, restic 0.19.1).

Reproduktionsrezept fuer docs/development/2026-11-15-s3-persource-iam-qualification.md
(Issue #35). Fuehrt gegen die lokale gepinnte RustFS-1.0.5-Instanz (Default
127.0.0.1:9100, TLS, Override QUAL_PERSOURCE_HOST/QUAL_PERSOURCE_BUCKET):

  A) Wartungsidentitaet (Root): Lock-Bucket (x-amz-bucket-object-lock-enabled:true)
     anlegen, Versionierung pruefen (ggf. nachziehen) und COMPLIANCE-DefaultRetention
     (1 Tag) setzen.
  B) pro Quelle (src-a, src-b) je einen User mit gescopepter Append-only-Policy
     anlegen und binden (set-user-or-group-policy); Bindung via
     idp/builtin/policy-entities pruefen; Credentials in 0600-Env-Dateien unter
     ~/lab/qual-persource-ap35/ schreiben (secrets.token_hex).
  C) mit je User-Credentials: restic init + Backup gegen
     s3:https://<host>/<bucket>/<prefix-je-quelle> (frischer Restic-Cache je Lauf);
     Lock-Lebenszyklus per SigV4-Polling mit User-Credentials; Lock-Objekt unter
     locks/ muss nach dem Backup entfernt sein; DELETE unter locks/ mit
     User-Credentials muss 204 liefern.
  D) Prune-Claim mit User-Credentials: zweites Backup (neue Datei), dann
     entfernt die Wartungsidentitaet den zweiten Snapshot (restic forget);
     prune mit User-Credentials -> DELETE auf Daten muss 403 liefern und die
     Daten muessen vorhanden bleiben (Append-only am echten Engine-Pfad).
     restic prune beachtet Packs ohne Indexeintrag nicht (Orphan-Packs bleiben
     unberuecksichtigt); der zu entfernende Bestand wird deshalb ueber forget
     eines Snapshots erzeugt.
  E) Quellenfremder Zugriff: User-A liest/schreibt auf Prefix von Quelle B
     (403 erwartet); BONUS-Kontrast: User mit bucket-weiter Policy.
  F) Cleanup: Objekte (Delete-Marker), User, Policyen entfernen; COMPLIANCE-Restand
     (Bucket mit Zeitstempel + gesperrte Versionen) bewusst dokumentieren.

Credentials werden ausschliesslich aus 0600-Lab-Env-Dateien gelesen und niemals
ausgegeben; synthetische Secrets via secrets.token_hex. Die kanonische Query
kommt in URL UND Signatur (MinIO-kompatible k=-Form; valueless Subressourcen
ohne '=' lieferten SignatureDoesNotMatch). Synthetische Daten; keine
Produktfreigabe.
"""

import hashlib
import hmac
import json
import os
import re
import secrets
import shutil
import signal
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timezone

HOST = os.environ.get("QUAL_PERSOURCE_HOST", "127.0.0.1:9100")
BUCKET = os.environ.get("QUAL_PERSOURCE_BUCKET",
                        "qual-persource-ap35-" + time.strftime("%Y%m%d-%H%M%S"))
ROOT_CREDS_FILE = os.path.expanduser("~/lab/rustfs-lab/rustfs.env")
RESTIC_ENV_FILE = os.path.expanduser("~/lab/rustfs-lab/restic.env")
CA = os.path.expanduser("~/lab/rustfs-lab/gen-certs/ca.pem")
RESTIC = os.path.expanduser("~/lab/nativelab/restic-ubos.1")
LAB_DIR = os.path.expanduser("~/lab/qual-persource-ap35")
PREFIX_A = "src-a"
PREFIX_B = "src-b"
POLICY_A = "qual-persource-src-a-appendonly-ap35"
POLICY_B = "qual-persource-src-b-appendonly-ap35"
POLICY_C = "qual-persource-bucketweit-ap35"
MB = 1024 * 1024
T0 = time.monotonic()
USERS = []

CTX = ssl.create_default_context(cafile=CA)


def sign(method, path, query="", payload=b"", creds=None, extra_headers=None):
    """SigV4 mit Extra-x-amz-Headern; kanonische Query in URL UND Signatur."""
    now = datetime.now(timezone.utc)
    amzdate = now.strftime("%Y%m%dT%H%M%SZ")
    datestamp = now.strftime("%Y%m%d")
    phash = hashlib.sha256(payload).hexdigest()
    # MinIO-kompatible Form: JEDES Paar als k= kanonisieren (leerer Wert behaelt '='),
    # sortiert, URI-encoded per Key/Value (unencodierter Slash -> 403).
    pairs = []
    for q in query.split("&"):
        if not q:
            continue
        k, _, v = q.partition("=")
        pairs.append(urllib.parse.quote(k, safe="") + "=" + urllib.parse.quote(v, safe=""))
    canon = "&".join(sorted(pairs))
    hdrs = {"host": HOST, "x-amz-content-sha256": phash, "x-amz-date": amzdate}
    for k, v in (extra_headers or {}).items():
        hdrs[k.lower()] = str(v).strip()
    names = sorted(hdrs)
    canonical_headers = "".join(f"{n}:{hdrs[n]}\n" for n in names)
    signed_headers = ";".join(names)
    canonical_request = "\n".join([method, path, canon, canonical_headers, signed_headers, phash])
    scope = f"{datestamp}/us-east-1/s3/aws4_request"
    sts = "\n".join(["AWS4-HMAC-SHA256", amzdate, scope,
                     hashlib.sha256(canonical_request.encode()).hexdigest()])

    def h(key, msg):
        return hmac.new(key, msg.encode(), hashlib.sha256).digest()

    k = h(h(h(h(("AWS4" + creds["RUSTFS_SECRET_KEY"]).encode(), datestamp), "us-east-1"),
            "s3"), "aws4_request")
    sig = hmac.new(k, sts.encode(), hashlib.sha256).hexdigest()
    headers = {"Authorization": f"AWS4-HMAC-SHA256 Credential={creds['RUSTFS_ACCESS_KEY']}/{scope}, "
                                f"SignedHeaders={signed_headers}, Signature={sig}",
               "x-amz-date": amzdate, "x-amz-content-sha256": phash}
    for k2, v2 in (extra_headers or {}).items():
        headers[k2] = v2
    return headers, canon


def request(method, path, query="", payload=b"", creds=None, extra_headers=None):
    headers, canon = sign(method, path, query, payload, creds, extra_headers)
    url = f"https://{HOST}{path}"
    if canon:
        url += "?" + canon
    req = urllib.request.Request(url, data=payload if payload else None,
                                 method=method, headers=headers)
    try:
        with urllib.request.urlopen(req, timeout=30, context=CTX) as r:
            body = r.read()
            hdrs = {k.lower(): v for k, v in r.headers.items()}
            return r.status, body, hdrs
    except urllib.error.HTTPError as e:
        body = e.read()
        hdrs = {k.lower(): v for k, v in e.headers.items()}
        return e.code, body, hdrs


def expect(st, want, what, body=b""):
    if st != want:
        raise RuntimeError(f"{what}: status {st} (erwartet {want}): "
                           f"{body.decode(errors='replace')[:200]}")


def load_env(path):
    env = {}
    with open(path) as f:
        for line in f:
            if "=" in line:
                k, v = line.strip().split("=", 1)
                env[k] = v
    return env


ROOT = load_env(ROOT_CREDS_FILE)
RESTIC_PASSWORD = load_env(RESTIC_ENV_FILE)["RESTIC_PASSWORD"]


def list_keys(prefix, creds, require_complete=True):
    """ListObjectsV2; liefert die Objektschluessel unter dem Prefix."""
    st, body, _ = request("GET", f"/{BUCKET}", query=f"list-type=2&prefix={prefix}", creds=creds)
    if st != 200:
        raise RuntimeError(f"ListObjectsV2 prefix={prefix!r} -> HTTP {st}: {body[:200]!r}")
    text = body.decode(errors="replace")
    if "<IsTruncated>true</IsTruncated>" in text and require_complete:
        raise RuntimeError(f"ListObjectsV2 prefix={prefix!r}: IsTruncated nicht erwartet")
    return re.findall(r"<Key>([^<]+)</Key>", text)


def appendonly_policy(prefix=None):
    """Append-only-Muster: Get/Put/List; Delete/Abort NUR unter locks/.
    prefix=None: bucket-weite Variante (Kontrast-User); sonst prefix-gescoped."""
    if prefix is None:
        obj_res = [f"arn:aws:s3:::{BUCKET}", f"arn:aws:s3:::{BUCKET}/*"]
        del_res = [f"arn:aws:s3:::{BUCKET}/{PREFIX_A}/locks/*",
                   f"arn:aws:s3:::{BUCKET}/{PREFIX_B}/locks/*"]
    else:
        obj_res = [f"arn:aws:s3:::{BUCKET}", f"arn:aws:s3:::{BUCKET}/{prefix}/*"]
        del_res = [f"arn:aws:s3:::{BUCKET}/{prefix}/locks/*"]
    return {"Version": "2012-10-17", "Statement": [
        {"Effect": "Allow", "Action": ["s3:DeleteObject", "s3:AbortMultipartUpload"],
         "Resource": del_res},
        {"Effect": "Allow", "Action": ["s3:GetObject", "s3:PutObject", "s3:ListBucket",
                                       "s3:GetBucketLocation"],
         "Resource": obj_res},
    ]}


def create_user(ak, sk, policy):
    st, body, _ = request("PUT", "/rustfs/admin/v3/add-user", query=f"accessKey={ak}",
                          payload=json.dumps({"secretKey": sk, "status": "enabled"}).encode(),
                          creds=ROOT)
    expect(st, 200, f"add-user {ak}", body)
    st, body, _ = request("PUT", "/rustfs/admin/v3/set-user-or-group-policy",
                          query=f"policyName={policy}&userOrGroup={ak}&isGroup=false",
                          creds=ROOT)
    expect(st, 200, f"set-user-or-group-policy {ak} -> {policy}", body)


def binding_visible(ak, policy):
    st, body, _ = request("GET", "/rustfs/admin/v3/idp/builtin/policy-entities", creds=ROOT)
    expect(st, 200, "idp/builtin/policy-entities", body)
    text = body.decode(errors="replace")
    return ak in text and policy in text


def write_env(path, ak, sk):
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
    with os.fdopen(fd, "w") as f:
        f.write(f"RUSTFS_ACCESS_KEY={ak}\nRUSTFS_SECRET_KEY={sk}\n")
    os.chmod(path, 0o600)


def restic(repo, args, creds, out_path=None):
    """Ruft die gepinnte Engine mit User-Credentials und frischem Cache auf."""
    env = dict(os.environ)
    env.update(
        AWS_ACCESS_KEY_ID=creds["RUSTFS_ACCESS_KEY"],
        AWS_SECRET_ACCESS_KEY=creds["RUSTFS_SECRET_KEY"],
        AWS_DEFAULT_REGION="us-east-1",
        RESTIC_PASSWORD=RESTIC_PASSWORD,
    )
    cache = tempfile.mkdtemp(prefix="restic-cache-persource-")
    env["RESTIC_CACHE_DIR"] = cache
    cmd = [RESTIC, "--repo", repo, "--cacert", CA] + list(args)
    try:
        if out_path:
            with open(out_path, "wb") as out:
                return subprocess.run(cmd, stdout=out, stderr=subprocess.PIPE, env=env)
        return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env)
    finally:
        shutil.rmtree(cache, ignore_errors=True)


def poll_locks(prefix, creds, stop_event, observations, interval=0.05):
    """Pollt locks/ mit User-Credentials; protokolliert jede Nichtleer-Beobachtung."""
    while not stop_event.is_set():
        try:
            keys = list_keys(f"{prefix}/locks/", creds)
        except Exception as e:  # Server kurz nicht erreichbar: als Beobachtung werten
            observations.append({"t": round(time.monotonic() - T0, 3), "error": str(e)[:120]})
            time.sleep(interval)
            continue
        if keys:
            observations.append({"t": round(time.monotonic() - T0, 3), "keys": sorted(keys)})
        time.sleep(interval)


def drain_locks(prefix, creds, timeout_s=8.0):
    """Nachlauf: bis locks/ leer ist weiterpollen (Abgleich, kein stiller Abschluss)."""
    deadline = time.monotonic() + timeout_s
    while time.monotonic() < deadline:
        if not list_keys(f"{prefix}/locks/", creds):
            return []
        time.sleep(0.05)
    return list_keys(f"{prefix}/locks/", creds)


def make_source(src_dir, files):
    os.makedirs(src_dir, exist_ok=True)
    for name, size_mb in files:
        path = os.path.join(src_dir, name)
        with open(path, "wb") as f:
            for _ in range(size_mb):
                f.write(os.urandom(MB))


def write_jsonl(name, rows):
    with open(os.path.join(LAB_DIR, name), "w") as f:
        for row in rows:
            f.write(json.dumps(row) + "\n")


def run_source(tag, prefix, user, src_dir, results):
    """restic init + Backup je Quelle mit User-Credentials; Lock-Lebenszyklus."""
    repo = f"s3:https://{HOST}/{BUCKET}/{prefix}"
    src = {"tag": tag, "repo_prefix": prefix}
    proc = restic(repo, ["init", "--repository-version", "2"], user,
                  out_path=os.path.join(LAB_DIR, f"init-{tag}.out"))
    if proc.returncode != 0:
        raise RuntimeError(f"init {tag} exit {proc.returncode}: {proc.stderr.decode()[:300]}")
    src["init_exit"] = 0
    make_source(src_dir, [("notizen.txt", 0), ("protokoll.txt", 0), ("gross1.bin", 48)])
    with open(os.path.join(src_dir, "notizen.txt"), "w") as f:
        f.write(f"Qualifikation per-Source-User {tag} (#35)\n" * 40)
    with open(os.path.join(src_dir, "protokoll.txt"), "w") as f:
        f.write("synthetischer Inhalt\n" * 120)
    stop = threading.Event()
    observations = []
    poller = threading.Thread(target=poll_locks, args=(prefix, user, stop, observations),
                              daemon=True)
    poller.start()
    t_start = time.monotonic()
    proc = restic(repo, ["backup", src_dir], user, out_path=os.path.join(LAB_DIR, f"backup-{tag}.log"))
    dur = time.monotonic() - t_start
    stop.set()
    poller.join()
    if proc.returncode != 0:
        raise RuntimeError(f"backup {tag} exit {proc.returncode}: {proc.stderr.decode()[:300]}")
    src["backup_exit"] = 0
    src["backup_dauer_s"] = round(dur, 2)
    src["polls"] = len(observations)
    src["lock_namen"] = sorted({k for row in observations for k in row.get("keys", [])})
    write_jsonl(f"locks-{tag}.jsonl", observations)
    remaining = drain_locks(prefix, user)
    src["locks_nach_backup"] = remaining
    if remaining:
        raise RuntimeError(f"backup {tag}: Lock-Objekte nach Backup nicht entfernt: {remaining}")
    probe_key = f"{prefix}/locks/qualprobe"
    st, body, _ = request("PUT", f"/{BUCKET}/{probe_key}", payload=b"lock-probe", creds=user)
    expect(st, 200, f"{tag} user PUT {probe_key}", body)
    st, body, _ = request("DELETE", f"/{BUCKET}/{probe_key}", creds=user)
    expect(st, 204, f"{tag} user DELETE {probe_key} (204 erlaubt)", body)
    src["delete_locks"] = 204
    snap = os.path.join(LAB_DIR, f"snapshots-{tag}.json")
    proc = restic(repo, ["snapshots", "--json"], user, out_path=snap)
    if proc.returncode != 0:
        raise RuntimeError(f"snapshots {tag} exit {proc.returncode}: {proc.stderr.decode()[:300]}")
    data = open(snap, "rb").read()
    src["snapshots_sha256"] = hashlib.sha256(data).hexdigest()
    src["snapshots_bytes"] = len(data)
    results[tag] = src
    print(f"[C:{tag}] init+backup ok ({dur:.1f}s, {len(observations)} Polls, "
          f"{len(src['lock_namen'])} Lock-Objekt(e), danach entfernt); DELETE locks/=204; "
          f"snapshots sha256={src['snapshots_sha256'][:16]}...")


def prune_phase(user, src_dir, results):
    """Prune-Claim mit User-Credentials: die Wartungsidentitaet entfernt einen
    Snapshot (Retention-Entscheidung), dann prune mit User-Credentials ->
    DELETE auf Daten muss 403 liefern (Append-only am echten Engine-Pfad).
    restic prune beachtet Packs ohne Indexeintrag nicht; der zu entfernende
    Bestand wird deshalb ueber forget eines Snapshots erzeugt."""
    repo = f"s3:https://{HOST}/{BUCKET}/{PREFIX_A}"
    pr = {}
    with open(os.path.join(src_dir, "gross2.bin"), "wb") as f:
        for _ in range(60):
            f.write(os.urandom(MB))
    proc = restic(repo, ["backup", src_dir], user,
                  out_path=os.path.join(LAB_DIR, "backup-src-a-2.log"))
    if proc.returncode != 0:
        raise RuntimeError(f"backup src-a (2) exit {proc.returncode}: "
                           f"{proc.stderr.decode()[:300]}")
    pr["backup2_exit"] = 0
    snap_path = os.path.join(LAB_DIR, "snapshots-vor-prune.json")
    proc = restic(repo, ["snapshots", "--json"], user, out_path=snap_path)
    if proc.returncode != 0:
        raise RuntimeError(f"snapshots (vor prune) exit {proc.returncode}: "
                           f"{proc.stderr.decode()[:300]}")
    snaps = json.loads(open(snap_path, "rb").read())
    pr["snapshots_vor_prune"] = len(snaps)
    if len(snaps) != 2:
        raise RuntimeError(f"prune-Vorbereitung: 2 Snapshots erwartet, {len(snaps)} gefunden")
    newest = max(snaps, key=lambda s: s["time"])
    pr["vergessener_snapshot"] = newest["short_id"]
    proc = restic(repo, ["forget", newest["id"]], ROOT,
                  out_path=os.path.join(LAB_DIR, "forget-src-a.log"))
    if proc.returncode != 0:
        raise RuntimeError(f"forget (Wartungsidentitaet) exit {proc.returncode}: "
                           f"{proc.stderr.decode()[:300]}")
    pr["forget_exit"] = 0
    vor = list_keys(f"{PREFIX_A}/data/", ROOT)
    pr["datenobjekte_vor_prune"] = len(vor)
    proc = restic(repo, ["prune"], user, out_path=os.path.join(LAB_DIR, "prune-src-a.log"))
    pr["prune_exit"] = proc.returncode
    err = proc.stderr.decode(errors="replace")
    with open(os.path.join(LAB_DIR, "prune-src-a.err"), "w") as f:
        f.write(err)
    pr["prune_stderr_403"] = ("403" in err or "AccessDenied" in err
                              or "access denied" in err.lower())
    if proc.returncode == 0:
        raise RuntimeError("prune mit User-Credentials erfolgreich - Append-only nicht "
                           "am Engine-Pfad belegt (DELETE auf Daten wurde nicht verweigert)")
    if not pr["prune_stderr_403"]:
        raise RuntimeError(f"prune fehlgeschlagen ohne 403/AccessDenied-Hinweis: {err[:300]}")
    nach = list_keys(f"{PREFIX_A}/data/", ROOT)
    pr["datenobjekte_nach_prune"] = len(nach)
    if len(nach) < len(vor):
        raise RuntimeError(f"prune: Datenobjekte verringert ({len(vor)} -> {len(nach)}) trotz 403")
    st, body, _ = request("GET", f"/{BUCKET}/{sorted(nach)[0]}", creds=ROOT)
    expect(st, 200, "Datenobjekt nach prune GET (Wartungsidentitaet)", body)
    snap2 = os.path.join(LAB_DIR, "snapshots-nach-prune.json")
    proc = restic(repo, ["snapshots", "--json"], user, out_path=snap2)
    if proc.returncode != 0:
        raise RuntimeError(f"snapshots nach prune exit {proc.returncode}: "
                           f"{proc.stderr.decode()[:300]}")
    snaps_nach = json.loads(open(snap2, "rb").read())
    pr["snapshots_nach_prune"] = len(snaps_nach)
    if len(snaps_nach) != 1:
        raise RuntimeError(f"prune: 1 Snapshot nach forget erwartet, {len(snaps_nach)} gefunden")
    results["prune"] = pr
    print(f"[D] Snapshot {pr['vergessener_snapshot']} von der Wartungsidentitaet entfernt; "
          f"prune (User-Credentials) exit {pr['prune_exit']} mit 403/AccessDenied; "
          f"Datenobjekte {len(vor)} -> {len(nach)} (nicht geloescht); snapshots weiterhin ok")


def cross_prefix_phase(user_a, user_c, results):
    """Quellenfremder Zugriff (User-A auf Prefix von Quelle B) + Kontrast."""
    xp = {}
    st, body, _ = request("GET", f"/{BUCKET}/{PREFIX_B}/config", creds=user_a)
    xp["a_get_b_config"] = st
    if st != 403:
        raise RuntimeError(f"Quellenfremder GET (User-A auf {PREFIX_B}/config): status {st} "
                           f"(erwartet 403): {body.decode(errors='replace')[:200]}")
    st, body, _ = request("PUT", f"/{BUCKET}/{PREFIX_B}/probe-fremd.bin", payload=b"fremd",
                          creds=user_a)
    xp["a_put_b_prefix"] = st
    if st != 403:
        raise RuntimeError(f"Quellenfremder PUT (User-A auf {PREFIX_B}/probe-fremd.bin): "
                           f"status {st} (erwartet 403)")
    st, body, _ = request("DELETE", f"/{BUCKET}/{PREFIX_B}/config", creds=user_a)
    xp["a_delete_b_config"] = st
    if st != 403:
        raise RuntimeError(f"Quellenfremder DELETE (User-A auf {PREFIX_B}/config): "
                           f"status {st} (erwartet 403)")
    keys_all = list_keys("", user_a)
    xp["a_list_bucket"] = 200
    xp["a_list_b_keys_sichtbar"] = any(k.startswith(f"{PREFIX_B}/") for k in keys_all)
    xp["a_list_b_keys_anzahl"] = len([k for k in keys_all if k.startswith(f"{PREFIX_B}/")])
    st, body, _ = request("GET", f"/{BUCKET}/{PREFIX_B}/config", creds=user_c)
    xp["c_get_b_config"] = st
    if st != 200:
        raise RuntimeError(f"Kontrast GET (User-C auf {PREFIX_B}/config): status {st} "
                           f"(erwartet 200): {body.decode(errors='replace')[:200]}")
    st, body, _ = request("PUT", f"/{BUCKET}/{PREFIX_B}/probe-c.bin", payload=b"c", creds=user_c)
    xp["c_put_b_prefix"] = st
    if st != 200:
        raise RuntimeError(f"Kontrast PUT (User-C auf {PREFIX_B}/probe-c.bin): "
                           f"status {st} (erwartet 200)")
    probe_key = f"{PREFIX_A}/locks/qualprobe-c"
    st, body, _ = request("PUT", f"/{BUCKET}/{probe_key}", payload=b"c", creds=user_c)
    expect(st, 200, f"Kontrast PUT {probe_key}", body)
    st, body, _ = request("DELETE", f"/{BUCKET}/{probe_key}", creds=user_c)
    xp["c_delete_locks"] = st
    if st != 204:
        raise RuntimeError(f"Kontrast DELETE (User-C auf {probe_key}): status {st} "
                           f"(erwartet 204)")
    results["quellenfremd"] = xp
    print(f"[E] User-A auf {PREFIX_B}: GET/PUT/DELETE je 403; ListBucket=200 "
          f"({xp['a_list_b_keys_anzahl']} B-Keys in der Liste sichtbar); "
          f"Kontrast User-C (bucket-weit): GET/PUT=200, DELETE locks/=204")


def cleanup(results):
    """Raeumt NUR eigene Ressourcen ab; COMPLIANCE-Restand bewusst dokumentieren."""
    cl = {}
    removed = 0
    for prefix in (f"{PREFIX_A}/", f"{PREFIX_B}/"):
        try:
            keys = list_keys(prefix, ROOT)
        except RuntimeError:
            keys = []
        for key in keys:
            request("DELETE", f"/{BUCKET}/{key}", creds=ROOT)
            removed += 1
    cl["delete_marker"] = removed
    st, body, _ = request("DELETE", f"/{BUCKET}", creds=ROOT)
    cl["bucket_delete"] = st  # erwartet 409 BucketNotEmpty (Restand)
    bucket_status = st
    for ak in USERS:
        request("DELETE", "/rustfs/admin/v3/remove-user", query=f"accessKey={ak}", creds=ROOT)
    for policy in (POLICY_A, POLICY_B, POLICY_C):
        request("DELETE", "/rustfs/admin/v3/remove-canned-policy",
                query=f"name={policy}", creds=ROOT)
    st, body, _ = request("GET", "/rustfs/admin/v3/list-users", creds=ROOT)
    cl["list_users_status"] = st
    cl["eigene_user_verblieben"] = sum(1 for ak in USERS
                                       if f'"{ak}"' in body.decode(errors="replace"))
    st, body, _ = request("GET", "/rustfs/admin/v3/list-canned-policies", creds=ROOT)
    cl["policies_status"] = st
    cl["eigene_policies_verblieben"] = sum(
        1 for p in (POLICY_A, POLICY_B, POLICY_C) if p in body.decode(errors="replace"))
    results["cleanup"] = cl
    print(f"[F] Cleanup: {removed} Objekte (Delete-Marker), Bucket-Delete HTTP {bucket_status} "
          f"(COMPLIANCE-Restand), User/Policyen entfernt; eigene User verblieben: "
          f"{cl['eigene_user_verblieben']}, eigene Policyen verblieben: "
          f"{cl['eigene_policies_verblieben']}")


def main():
    os.makedirs(LAB_DIR, exist_ok=True)
    os.chmod(LAB_DIR, 0o700)
    results = {}
    for name in ("user-src-a.env", "user-src-b.env", "user-kontrast.env"):
        path = os.path.join(LAB_DIR, name)
        if os.path.exists(path):
            os.remove(path)
    ak_a, sk_a = "LABQ" + secrets.token_hex(5).upper(), secrets.token_hex(32)
    ak_b, sk_b = "LABQ" + secrets.token_hex(5).upper(), secrets.token_hex(32)
    ak_c, sk_c = "LABQ" + secrets.token_hex(5).upper(), secrets.token_hex(32)
    USERS.extend([ak_a, ak_b, ak_c])
    user_a = {"RUSTFS_ACCESS_KEY": ak_a, "RUSTFS_SECRET_KEY": sk_a}
    user_b = {"RUSTFS_ACCESS_KEY": ak_b, "RUSTFS_SECRET_KEY": sk_b}
    user_c = {"RUSTFS_ACCESS_KEY": ak_c, "RUSTFS_SECRET_KEY": sk_c}
    try:
        # --- Sanity: Engine + dokumentierter Admin-Pfad erreichbar ---
        st, body, _ = request("GET", "/rustfs/admin/v3/list-users", creds=ROOT)
        expect(st, 200, "Sanity list-users (dokumentierter Pfad)", body)

        # --- A: Lock-Bucket, Versionierung, COMPLIANCE-DefaultRetention ---
        st, body, _ = request("PUT", f"/{BUCKET}", creds=ROOT,
                              extra_headers={"x-amz-bucket-object-lock-enabled": "true"})
        if st not in (200, 409):
            raise RuntimeError(f"CreateBucket (Lock-Header): status {st}: {body[:300]!r}")
        print(f"[A] CreateBucket {BUCKET} -> HTTP {st}" + (" (existiert)" if st == 409 else ""))
        st, body, _ = request("GET", f"/{BUCKET}", query="versioning", creds=ROOT)
        expect(st, 200, "GetVersioning", body)
        versioning_auto = "<Status>Enabled</Status>" in body.decode(errors="replace")
        if not versioning_auto:
            st, body, _ = request(
                "PUT", f"/{BUCKET}", query="versioning",
                payload=b"<VersioningConfiguration><Status>Enabled</Status></VersioningConfiguration>",
                creds=ROOT)
            expect(st, 200, "PutVersioning (nachziehen)", body)
        results["bucket"] = {"name": BUCKET, "versioning_auto": versioning_auto}
        print(f"[A] Versionierung Enabled (durch Lock-Header: {versioning_auto})")
        lock_xml = (b"<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled>"
                    b"<Rule><DefaultRetention><Mode>COMPLIANCE</Mode><Days>1</Days>"
                    b"</DefaultRetention></Rule></ObjectLockConfiguration>")
        st, body, _ = request("PUT", f"/{BUCKET}", query="object-lock", payload=lock_xml,
                              creds=ROOT)
        expect(st, 200, "PutObjectLockConfiguration (COMPLIANCE, 1 Tag)", body)
        st, body, _ = request("GET", f"/{BUCKET}", query="object-lock", creds=ROOT)
        expect(st, 200, "GetObjectLockConfiguration", body)
        lock_txt = body.decode(errors="replace")
        if "<Mode>COMPLIANCE</Mode>" not in lock_txt or "<Days>1</Days>" not in lock_txt:
            raise RuntimeError(f"COMPLIANCE-DefaultRetention nicht sichtbar: {lock_txt[:200]}")
        results["bucket"]["retention"] = "COMPLIANCE/1d"
        print("[A] Object Lock COMPLIANCE/1 Tag gesetzt")

        # --- B: Policyen, User, Bindung, 0600-Env-Dateien ---
        for policy, prefix in ((POLICY_A, PREFIX_A), (POLICY_B, PREFIX_B), (POLICY_C, None)):
            st, body, _ = request("PUT", "/rustfs/admin/v3/add-canned-policy",
                                  query=f"name={policy}",
                                  payload=json.dumps(appendonly_policy(prefix)).encode(),
                                  creds=ROOT)
            expect(st, 200, f"add-canned-policy {policy}", body)
        for ak, sk, policy, path_name in (
                (ak_a, sk_a, POLICY_A, "user-src-a.env"),
                (ak_b, sk_b, POLICY_B, "user-src-b.env"),
                (ak_c, sk_c, POLICY_C, "user-kontrast.env")):
            create_user(ak, sk, policy)
            write_env(os.path.join(LAB_DIR, path_name), ak, sk)
        bindings = {POLICY_A: binding_visible(ak_a, POLICY_A),
                    POLICY_B: binding_visible(ak_b, POLICY_B),
                    POLICY_C: binding_visible(ak_c, POLICY_C)}
        if not all(bindings.values()):
            raise RuntimeError(f"Bindung nicht sichtbar: {bindings}")
        results["users"] = {"bindings": bindings, "anzahl": 3,
                            "env_dateien": ["user-src-a.env", "user-src-b.env",
                                            "user-kontrast.env"],
                            "access_keys": list(USERS)}
        print(f"[B] 3 User angelegt + gebunden, 0600-Env-Dateien geschrieben: "
              f"{sum(bindings.values())}/3 Bindungen sichtbar")

        # --- C: restic init + Backup je Quelle (User-Credentials) ---
        run_source("src-a", PREFIX_A, user_a, os.path.join(LAB_DIR, "src-a"), results)
        run_source("src-b", PREFIX_B, user_b, os.path.join(LAB_DIR, "src-b"), results)

        # --- D: Prune-Claim (User-A) ---
        prune_phase(user_a, os.path.join(LAB_DIR, "src-a"), results)

        # --- E: Quellenfremder Zugriff + Kontrast ---
        cross_prefix_phase(user_a, user_c, results)
    finally:
        # --- F: Cleanup (auch bei Fehler); Restand dokumentieren ---
        try:
            cleanup(results)
        except Exception as e:
            print(f"[F] Cleanup-FEHLER: {e}")
        with open(os.path.join(LAB_DIR, "summary.json"), "w") as f:
            json.dump(results, f, indent=2)
        print("[done] summary.json geschrieben")


if __name__ == "__main__":
    main()
