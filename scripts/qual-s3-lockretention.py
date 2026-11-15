#!/usr/bin/env python3
"""Qualifikation: restic-Lock-Lebenszyklus unter COMPLIANCE-Lock-Buckets (RustFS 1.0.5, restic 0.19.1).

Reproduktionsrezept fuer docs/development/2026-11-15-s3-lockretention-qualification.md
(Issue #35; offener Punkt 'restic-Lockdateien unter COMPLIANCE' aus der
Object-Lock-Qualifikation). Fuehrt gegen die lokale gepinnte RustFS-1.0.5-Instanz
(127.0.0.1:9100, TLS, Override RUSTFS_QUAL_HOST):

  A) Lock-Bucket (x-amz-bucket-object-lock-enabled) + Versioning +
     COMPLIANCE-DefaultRetention 1 Tag: restic init + Backup; welche Objekte
     scheitern am DELETE, laeuft der Backup durch, welche Reste bleiben
     (Current-View locks/ vs. ?versions-Residuum: Lock-Version + Delete-Marker)?
  B) zweiter Backup-Lauf auf demselben Repo; snapshots (zweimal,
     byte-identisch, Lock-Leak je Aufruf) und exklusiver `restic check`.
  C) Mustervergleich: Versioned-Lock-Bucket OHNE DefaultRetention: gleiche
     Mechanik, aber Reste loeschbar (DELETE ?versionId -> 204)?
  D) S3-Lifecycle je Prefix (PUT ?lifecycle, Filter prefix locks/): Days-Regel
     akzeptiert (200/501)? Date-Regel ausdrueckbar (kurzes Fenster)? Wirkung im
     Pollfenster differenziell auf beiden Buckets?
  E) Cleanup und Verdict-Daten (summary.json).

Hintergrund: restic-0.19.1-Remove ist ein plain DELETE ohne versionId
(minio.RemoveObjectOptions{}) - unter Versionierung entsteht ein Delete-Marker
(204), die Version bleibt als nicht-aktueller Rest erhalten.

Credentials werden ausschliesslich aus der 0600-Lab-Env-Datei gelesen und niemals
ausgegeben. Eigene Buckets: Praefix qual-lockret-ap35- mit UTC-Zeitstempel im
Namen; der COMPLIANCE-Bucket bleibt bewusst bis zum Retentionsablauf (Residuum),
die beiden anderen Buckets werden je Lauf vollstaendig entfernt. Synthetische
Daten; keine Produktfreigabe.
"""

import hashlib
import hmac
import json
import os
import re
import shutil
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone

HOST = os.environ.get("RUSTFS_QUAL_HOST", "127.0.0.1:9100")
CREDS_FILE = os.environ.get("RUSTFS_QUAL_CREDS",
                            os.path.expanduser("~/lab/rustfs-lab/rustfs.env"))
PASS_FILE = os.path.expanduser("~/lab/rustfs-lab/restic.env")
CA = os.path.expanduser("~/lab/rustfs-lab/gen-certs/ca.pem")
RESTIC = os.path.expanduser("~/lab/nativelab/restic-ubos.1")
LAB_DIR = os.path.expanduser("~/lab/qual-lockret-ap35")
SRC_DIR = os.path.join(LAB_DIR, "src")
MB = 1024 * 1024
NS = "http://s3.amazonaws.com/doc/2006-03-01/"
OWN_PREFIX = "qual-lockret-ap35-"

TS = time.strftime("%Y%m%d-%H%M%S", time.gmtime())
BUCKET_COMPLIANCE = f"{OWN_PREFIX}compliance-{TS}"
BUCKET_FLOW = f"{OWN_PREFIX}flow-{TS}"
BUCKET_LC = f"{OWN_PREFIX}lifecycle-{TS}"
PREFIX = "qual-lr"

T0 = time.monotonic()
CACHE_DIR = tempfile.mkdtemp(prefix="restic-lockret-")


def log(tag, msg):
    print(f"[{tag}] {msg}", flush=True)


# --- SigV4 mit erweiterten x-amz-*-Headern (alle signiert; Lab-Helper unveraendert) ---

def load_creds():
    creds = {}
    with open(CREDS_FILE) as f:
        for line in f:
            if "=" in line:
                k, v = line.strip().split("=", 1)
                creds[k] = v
    if "RUSTFS_ACCESS_KEY" not in creds or "RUSTFS_SECRET_KEY" not in creds:
        raise RuntimeError(f"{CREDS_FILE} enthaelt keine RUSTFS_ACCESS_KEY/SECRET_KEY")
    return creds["RUSTFS_ACCESS_KEY"], creds["RUSTFS_SECRET_KEY"]


_AK, _SK = load_creds()
_SSL_CTX = ssl.create_default_context(cafile=CA)


def s3(method, path, query="", payload=b"", extra_headers=None):
    """SigV4-Request; kanonische Query sortiert+URI-encoded, x-amz-*-Header signiert."""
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
    canon_query = "&".join(sorted(pairs))
    headers = {"host": HOST, "x-amz-content-sha256": phash, "x-amz-date": amzdate}
    for k, v in (extra_headers or {}).items():
        headers[k.lower()] = v
    names = sorted(headers)
    canonical_headers = "".join(f"{n}:{headers[n]}\n" for n in names)
    signed_headers = ";".join(names)
    canonical_request = "\n".join(
        [method, path, canon_query, canonical_headers, signed_headers, phash])
    scope = f"{datestamp}/us-east-1/s3/aws4_request"
    string_to_sign = "\n".join(
        ["AWS4-HMAC-SHA256", amzdate, scope,
         hashlib.sha256(canonical_request.encode()).hexdigest()])

    def _h(key, msg):
        return hmac.new(key, msg.encode(), hashlib.sha256).digest()

    key = _h(_h(_h(_h(("AWS4" + _SK).encode(), datestamp), "us-east-1"), "s3"), "aws4_request")
    sig = hmac.new(key, string_to_sign.encode(), hashlib.sha256).hexdigest()
    out = {"Authorization": (f"AWS4-HMAC-SHA256 Credential={_AK}/{scope}, "
                             f"SignedHeaders={signed_headers}, Signature={sig}"),
           "x-amz-date": amzdate, "x-amz-content-sha256": phash}
    for k, v in (extra_headers or {}).items():
        out[k.lower()] = v
    url = f"https://{HOST}{path}"
    if query:
        url += "?" + query
    req = urllib.request.Request(url, data=payload if payload else None,
                                 method=method, headers=out)
    try:
        with urllib.request.urlopen(req, timeout=30, context=_SSL_CTX) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()


# --- S3-Hilfen ---

def create_bucket(bucket, lock_enabled):
    extra = {"x-amz-bucket-object-lock-enabled": "true"} if lock_enabled else None
    st, body = s3("PUT", f"/{bucket}", extra_headers=extra)
    if st not in (200, 409):
        raise RuntimeError(f"CreateBucket {bucket} -> HTTP {st}: {body[:200]!r}")
    return st


def get_object_lock_config(bucket):
    st, body = s3("GET", f"/{bucket}", query="object-lock")
    return st, body.decode(errors="replace")


def put_default_retention(bucket, mode, days):
    xml = (f'<ObjectLockConfiguration xmlns="{NS}">'
           f'<ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention>'
           f'<Mode>{mode}</Mode><Days>{days}</Days></DefaultRetention></Rule>'
           f'</ObjectLockConfiguration>').encode()
    st, body = s3("PUT", f"/{bucket}", query="object-lock", payload=xml)
    return st, body.decode(errors="replace")


def get_retention(bucket, key):
    st, body = s3("GET", f"/{bucket}/{key}", query="retention")
    return st, body.decode(errors="replace")


def put_lifecycle(bucket, rule_xml):
    xml = (f'<LifecycleConfiguration xmlns="{NS}"><Rule>{rule_xml}</Rule>'
           f'</LifecycleConfiguration>').encode()
    st, body = s3("PUT", f"/{bucket}", query="lifecycle", payload=xml)
    return st, body.decode(errors="replace")


def lifecycle_rule_days(rule_id, prefix, days):
    return (f'<ID>{rule_id}</ID><Filter><Prefix>{prefix}</Prefix></Filter>'
            f'<Status>Enabled</Status><Expiration><Days>{days}</Days></Expiration>')


def lifecycle_rule_date(rule_id, prefix, date_iso):
    return (f'<ID>{rule_id}</ID><Filter><Prefix>{prefix}</Prefix></Filter>'
            f'<Status>Enabled</Status><Expiration><Date>{date_iso}</Date></Expiration>')


def get_lifecycle(bucket):
    st, body = s3("GET", f"/{bucket}", query="lifecycle")
    return st, body.decode(errors="replace")


def delete_lifecycle(bucket):
    st, body = s3("DELETE", f"/{bucket}", query="lifecycle")
    return st, body.decode(errors="replace")


def list_keys(bucket, prefix):
    """ListObjectsV2 = Current-View (nicht-aktuelle Versionen/Marker unsichtbar)."""
    st, body = s3("GET", f"/{bucket}", query=f"list-type=2&prefix={prefix}")
    if st != 200:
        raise RuntimeError(f"ListObjectsV2 {bucket}/{prefix} -> HTTP {st}: {body[:200]!r}")
    text = body.decode(errors="replace")
    if "<IsTruncated>true</IsTruncated>" in text:
        raise RuntimeError(f"ListObjectsV2 {bucket}/{prefix}: IsTruncated=true nicht erwartet")
    return sorted(re.findall(r"<Key>([^<]+)</Key>", text))


def list_versions(bucket):
    st, body = s3("GET", f"/{bucket}", query="versions")
    if st != 200:
        raise RuntimeError(f"ListVersions {bucket} -> HTTP {st}: {body[:200]!r}")
    text = body.decode(errors="replace")
    if "<IsTruncated>true</IsTruncated>" in text:
        raise RuntimeError(f"ListVersions {bucket}: IsTruncated=true nicht erwartet")
    items = []
    for m in re.finditer(r"<(Version|DeleteMarker)>(.*?)</\1>", text, re.S):
        block = m.group(2)
        k = re.search(r"<Key>([^<]+)</Key>", block)
        v = re.search(r"<VersionId>([^<]+)</VersionId>", block)
        if k and v:
            items.append({"key": k.group(1), "version_id": v.group(1),
                          "delete_marker": m.group(1) == "DeleteMarker"})
    return items


def put_object(bucket, key, payload):
    st, body = s3("PUT", f"/{bucket}/{key}", payload=payload)
    if st != 200:
        raise RuntimeError(f"PUT {bucket}/{key} -> HTTP {st}: {body[:200]!r}")


# --- restic-Hilfen ---

def restic_env():
    env = dict(os.environ)
    env.pop("RESTIC_PASSWORD", None)
    env["RESTIC_CACHE_DIR"] = CACHE_DIR
    env["AWS_ACCESS_KEY_ID"] = _AK
    env["AWS_SECRET_ACCESS_KEY"] = _SK
    env["AWS_DEFAULT_REGION"] = "us-east-1"
    return env


def repo_url(bucket):
    return f"s3:https://{HOST}/{bucket}/{PREFIX}"


def restic(bucket, args, out_path=None):
    """Ruft die gepinnte Engine auf; Passwort ueber die 0600-Env-Datei (nicht ausgegeben)."""
    cmd = ([RESTIC, "--repo", repo_url(bucket), "--password-file", PASS_FILE,
            "--cacert", CA] + list(args))
    if out_path:
        with open(out_path, "wb") as out:
            proc = subprocess.run(cmd, stdout=out, stderr=subprocess.PIPE,
                                  env=restic_env())
    else:
        proc = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                              env=restic_env())
    return proc


def start_backup(bucket, out_path):
    cmd = ([RESTIC, "--repo", repo_url(bucket), "--password-file", PASS_FILE,
            "--cacert", CA, "backup", SRC_DIR])
    with open(out_path, "wb") as out:
        return subprocess.Popen(cmd, stdout=out, stderr=subprocess.STDOUT,
                                env=restic_env())


def warn_lines(proc=None, log_path=None):
    """Stderr-Zeilen mit Entfernungs-/Warnungsbezug (keine Secrets)."""
    if log_path:
        text = open(log_path, errors="replace").read()
    else:
        text = proc.stderr.decode(errors="replace")
    return [ln.strip() for ln in text.splitlines()
            if "unlocking" in ln or "unable" in ln or "warning" in ln.lower()]


def make_source():
    os.makedirs(SRC_DIR, exist_ok=True)
    with open(os.path.join(SRC_DIR, "notizen.txt"), "w") as f:
        f.write("Qualifikation Lock-Retention/Lock-Lebenszyklus (#35)\n" * 40)
    with open(os.path.join(SRC_DIR, "gross1.bin"), "wb") as f:
        for _ in range(24):
            f.write(os.urandom(MB))
    with open(os.path.join(SRC_DIR, "gross2.bin"), "wb") as f:
        for _ in range(24):
            f.write(os.urandom(MB))


def grow_source():
    with open(os.path.join(SRC_DIR, "gross1.bin"), "ab") as f:
        f.write(os.urandom(4 * MB))
    with open(os.path.join(SRC_DIR, "gross3.bin"), "wb") as f:
        for _ in range(24):
            f.write(os.urandom(MB))


def poll_locks(bucket, stop_event, observations, interval=0.02):
    while not stop_event.is_set():
        try:
            keys = list_keys(bucket, f"{PREFIX}/locks/")
        except Exception as e:
            observations.append({"t": round(time.monotonic() - T0, 3),
                                 "error": str(e)[:120]})
            time.sleep(interval)
            continue
        if keys:
            observations.append({"t": round(time.monotonic() - T0, 3), "keys": keys})
        time.sleep(interval)


def locks_residue(bucket):
    """Lock-Reste ueber ?versions: nicht-aktuelle Versionen + Delete-Marker unter locks/."""
    items = [i for i in list_versions(bucket)
             if i["key"].startswith(f"{PREFIX}/locks/")]
    return {"versionen": [i for i in items if not i["delete_marker"]],
            "marker": [i for i in items if i["delete_marker"]]}


def save_snapshots(bucket, tag):
    paths = []
    for i in (1, 2):
        p = os.path.join(LAB_DIR, f"snapshots-{tag}-{i}.json")
        proc = restic(bucket, ["snapshots", "--json"], out_path=p)
        if proc.returncode != 0:
            raise RuntimeError(f"snapshots {tag}.{i} exit {proc.returncode}: "
                               f"{proc.stderr.decode()[:300]}")
        paths.append(p)
    b1 = open(paths[0], "rb").read()
    b2 = open(paths[1], "rb").read()
    return {"tag": tag, "sha256": [hashlib.sha256(b1).hexdigest(),
                                   hashlib.sha256(b2).hexdigest()],
            "bytes": [len(b1), len(b2)], "byte_identisch": b1 == b2}


def next_midnight_utc():
    now = datetime.now(timezone.utc)
    return (now + timedelta(days=1)).replace(hour=0, minute=0, second=0,
                                             microsecond=0)


def poll_markers(targets, timeout_s=120.0, interval=5.0):
    """Pollt (bucket, key)-Paare bis der Key aus der Listung faellt (lifecycle)."""
    gone = {t: False for t in targets}
    deadline = time.monotonic() + timeout_s
    while time.monotonic() < deadline and not all(gone.values()):
        for (bucket, key), done in list(gone.items()):
            if done:
                continue
            if key not in list_keys(bucket, "locks/"):
                gone[(bucket, key)] = True
        if not all(gone.values()):
            time.sleep(interval)
    return {f"{b}/{k}": g for (b, k), g in gone.items()}


def cleanup_own_bucket(bucket):
    """Entfernt alle Versionen (inkl. Delete-Marker) und den eigenen Bucket."""
    if not bucket.startswith(OWN_PREFIX):
        raise RuntimeError(f"Weigere Cleanup fremden Buckets: {bucket}")
    for item in list_versions(bucket):
        st, body = s3("DELETE", f"/{bucket}/{item['key']}",
                      query=f"versionId={item['version_id']}")
        if st not in (204, 404):
            raise RuntimeError(f"DELETE {item['key']} "
                               f"({item['version_id'][:8]}...) -> HTTP {st}: {body[:200]!r}")
    st, body = s3("DELETE", f"/{bucket}")
    if st != 204:
        raise RuntimeError(f"DELETE bucket {bucket} -> HTTP {st}: {body[:200]!r}")
    st, _ = s3("GET", f"/{bucket}", query="versions")
    if st != 404:
        raise RuntimeError(f"Bucket {bucket} danach noch erreichbar (HTTP {st})")


def main():
    os.makedirs(LAB_DIR, exist_ok=True)
    results = {"ts": TS, "host": HOST,
               "restic_sha256": hashlib.sha256(open(RESTIC, "rb").read()).hexdigest(),
               "restic_version": subprocess.run(
                   [RESTIC, "version"], stdout=subprocess.PIPE,
                   stderr=subprocess.PIPE).stdout.decode().strip()}
    log("setup", f"restic pin {results['restic_sha256'][:16]}... "
                 f"({results['restic_version']})")

    # --- Phase A: COMPLIANCE-Lock-Bucket, restic init + Backup ---
    create_bucket(BUCKET_COMPLIANCE, lock_enabled=True)
    st, body = get_object_lock_config(BUCKET_COMPLIANCE)
    results["compliance_lock_config_vor_put"] = {"status": st, "body": body[:300]}
    st, body = put_default_retention(BUCKET_COMPLIANCE, "COMPLIANCE", 1)
    if st != 200:
        raise RuntimeError(f"PUT ?object-lock COMPLIANCE -> HTTP {st}: {body[:200]}")
    st, body = get_object_lock_config(BUCKET_COMPLIANCE)
    if st != 200 or "COMPLIANCE" not in body or "<Days>1</Days>" not in body:
        raise RuntimeError(f"Lock-Config danach unerwartet: HTTP {st}: {body[:300]}")
    st, vbody = s3("GET", f"/{BUCKET_COMPLIANCE}", query="versioning")
    if st != 200 or "<Status>Enabled</Status>" not in vbody.decode(errors="replace"):
        raise RuntimeError(f"Versioning auf Lock-Bucket unerwartet: HTTP {st}")
    results["compliance_config"] = {"object_lock": body[:400],
                                    "versioning_enabled": True}
    log("A", f"Bucket {BUCKET_COMPLIANCE}: Lock enabled, COMPLIANCE 1 Tag, Versioning Enabled")

    proc = restic(BUCKET_COMPLIANCE, ["init", "--repository-version", "2"],
                  out_path=os.path.join(LAB_DIR, "init-compliance.out"))
    if proc.returncode != 0:
        raise RuntimeError(f"init (COMPLIANCE) exit {proc.returncode}: "
                           f"{proc.stderr.decode()[:300]}")
    results["compliance_init"] = {"exit": 0,
                                  "locks_current_view": list_keys(BUCKET_COMPLIANCE, f"{PREFIX}/locks/")}
    log("A", "init exit 0, locks/ (current view) leer")

    make_source()
    stop = threading.Event()
    observations = []
    poller = threading.Thread(target=poll_locks,
                              args=(BUCKET_COMPLIANCE, stop, observations), daemon=True)
    poller.start()
    b1_log = os.path.join(LAB_DIR, "backup1-compliance.log")
    t_start = time.monotonic()
    proc = start_backup(BUCKET_COMPLIANCE, b1_log)
    proc.wait()
    dur1 = time.monotonic() - t_start
    stop.set()
    poller.join()
    if proc.returncode != 0:
        raise RuntimeError(f"backup 1 (COMPLIANCE) exit {proc.returncode}: "
                           f"{open(b1_log, errors='replace').read()[:500]}")
    warns1 = warn_lines(log_path=b1_log)
    if warns1:
        raise RuntimeError(f"backup 1 (COMPLIANCE) mit Warnungen - unerwartet: {warns1[:4]}")
    locks_current = list_keys(BUCKET_COMPLIANCE, f"{PREFIX}/locks/")
    if locks_current:
        raise RuntimeError(f"locks/ (current view) nach Backup nicht leer: {locks_current}")
    residue = locks_residue(BUCKET_COMPLIANCE)
    if not residue["versionen"] or not residue["marker"]:
        raise RuntimeError("keine Lock-Reste (Version+Marker) in ?versions - unerwartet")
    lv = residue["versionen"][0]
    st, body = s3("DELETE", f"/{BUCKET_COMPLIANCE}/{lv['key']}",
                  query=f"versionId={lv['version_id']}")
    if st != 403:
        raise RuntimeError(f"DELETE ?versionId auf Lock-Version -> HTTP {st}, "
                           f"erwartet 403 (Retention): {body[:200]!r}")
    err_msg = body.decode(errors="replace")
    retain_until = re.search(r"cannot be deleted until ([^<]+)", err_msg)
    seen = sorted({k for row in observations for k in row.get("keys", [])})
    results["compliance_backup1"] = {
        "exit": 0, "dauer_s": round(dur1, 2), "polls": len(observations),
        "lock_objekte_beobachtet": seen,
        "locks_current_view_nachlauf": locks_current,
        "residuum_locks": {"versionen": len(residue["versionen"]),
                           "marker": len(residue["marker"])},
        "delete_lock_version": {"status": 403,
                                "message": err_msg[:280]},
        "warnungen": warns1,
    }
    with open(os.path.join(LAB_DIR, "locks-backup1-compliance.jsonl"), "w") as f:
        for row in observations:
            f.write(json.dumps(row) + "\n")
    log("A", f"backup1 {dur1:.1f}s exit 0 ohne Warnungen; locks/ (view) leer; "
             f"Residuum: {len(residue['versionen'])} Version + {len(residue['marker'])} Marker; "
             f"DELETE ?versionId -> 403 (bis {retain_until.group(1) if retain_until else '?'})")

    # --- Phase B: zweiter Lauf; snapshots (Lock-Leak); exklusiver check ---
    grow_source()
    b2_log = os.path.join(LAB_DIR, "backup2-compliance.log")
    t_start = time.monotonic()
    proc = start_backup(BUCKET_COMPLIANCE, b2_log)
    proc.wait()
    dur2 = time.monotonic() - t_start
    if proc.returncode != 0:
        raise RuntimeError(f"backup 2 (COMPLIANCE) exit {proc.returncode}: "
                           f"{open(b2_log, errors='replace').read()[:500]}")
    warns2 = warn_lines(log_path=b2_log)
    if warns2:
        raise RuntimeError(f"backup 2 (COMPLIANCE) mit Warnungen - unerwartet: {warns2[:4]}")
    res2 = locks_residue(BUCKET_COMPLIANCE)
    locks_current2 = list_keys(BUCKET_COMPLIANCE, f"{PREFIX}/locks/")
    snaps = save_snapshots(BUCKET_COMPLIANCE, "compliance")
    if not snaps["byte_identisch"]:
        raise RuntimeError("snapshots (COMPLIANCE) nicht byte-identisch")
    res3 = locks_residue(BUCKET_COMPLIANCE)
    proc = restic(BUCKET_COMPLIANCE, ["check"],
                  out_path=os.path.join(LAB_DIR, "check-compliance.out"))
    if proc.returncode != 0:
        raise RuntimeError(f"check (COMPLIANCE) exit {proc.returncode}: "
                           f"{proc.stderr.decode()[:300]}")
    res4 = locks_residue(BUCKET_COMPLIANCE)
    results["compliance_backup2"] = {
        "exit": 0, "dauer_s": round(dur2, 2), "warnungen": warns2,
        "locks_current_view_nachlauf": locks_current2,
        "residuum_locks_nach_backup2": {"versionen": len(res2["versionen"]),
                                        "marker": len(res2["marker"])},
        "snapshots": snaps,
        "residuum_locks_nach_snapshots": {"versionen": len(res3["versionen"]),
                                          "marker": len(res3["marker"])},
        "check_exit": 0,
        "residuum_locks_nach_check": {"versionen": len(res4["versionen"]),
                                      "marker": len(res4["marker"])},
    }
    log("B", f"backup2 {dur2:.1f}s exit 0; Residuum nach backup2: "
             f"{len(res2['versionen'])}+{len(res2['marker'])}, nach snapshots x2: "
             f"{len(res3['versionen'])}+{len(res3['marker'])}, check exit 0, "
             f"Residuum danach: {len(res4['versionen'])}+{len(res4['marker'])}")

    # --- Phase C: Mustervergleich ohne DefaultRetention ---
    create_bucket(BUCKET_FLOW, lock_enabled=True)
    st, body = get_object_lock_config(BUCKET_FLOW)
    if st != 200 or "<DefaultRetention>" in body:
        raise RuntimeError(f"Flow-Bucket Lock-Config unerwartet: HTTP {st}: {body[:300]}")
    proc = restic(BUCKET_FLOW, ["init", "--repository-version", "2"],
                  out_path=os.path.join(LAB_DIR, "init-flow.out"))
    if proc.returncode != 0:
        raise RuntimeError(f"init (Flow) exit {proc.returncode}: {proc.stderr.decode()[:300]}")
    b1f_log = os.path.join(LAB_DIR, "backup1-flow.log")
    t_start = time.monotonic()
    proc = start_backup(BUCKET_FLOW, b1f_log)
    proc.wait()
    dur1f = time.monotonic() - t_start
    if proc.returncode != 0:
        raise RuntimeError(f"backup 1 (Flow) exit {proc.returncode}: "
                           f"{open(b1f_log, errors='replace').read()[:500]}")
    warns1f = warn_lines(log_path=b1f_log)
    locks1f = list_keys(BUCKET_FLOW, f"{PREFIX}/locks/")
    res1f = locks_residue(BUCKET_FLOW)
    idx1 = len(list_keys(BUCKET_FLOW, f"{PREFIX}/index/"))
    b2f_log = os.path.join(LAB_DIR, "backup2-flow.log")
    t_start = time.monotonic()
    proc = start_backup(BUCKET_FLOW, b2f_log)
    proc.wait()
    dur2f = time.monotonic() - t_start
    if proc.returncode != 0:
        raise RuntimeError(f"backup 2 (Flow) exit {proc.returncode}: "
                           f"{open(b2f_log, errors='replace').read()[:500]}")
    warns2f = warn_lines(log_path=b2f_log)
    locks2f = list_keys(BUCKET_FLOW, f"{PREFIX}/locks/")
    res2f = locks_residue(BUCKET_FLOW)
    idx2 = len(list_keys(BUCKET_FLOW, f"{PREFIX}/index/"))
    snaps_f = save_snapshots(BUCKET_FLOW, "flow")
    if not snaps_f["byte_identisch"]:
        raise RuntimeError("snapshots (Flow) nicht byte-identisch")
    # Differenz: Reste ohne DefaultRetention loeschbar (DELETE ?versionId -> 204)
    flv = res2f["versionen"][0]
    st, body = s3("DELETE", f"/{BUCKET_FLOW}/{flv['key']}",
                  query=f"versionId={flv['version_id']}")
    if st != 204:
        raise RuntimeError(f"DELETE ?versionId auf Flow-Lock-Version -> HTTP {st}, "
                           f"erwartet 204 (loeschbar): {body[:200]!r}")
    proc = restic(BUCKET_FLOW, ["check"],
                  out_path=os.path.join(LAB_DIR, "check-flow.out"))
    if proc.returncode != 0:
        raise RuntimeError(f"check (Flow) exit {proc.returncode}: {proc.stderr.decode()[:300]}")
    results["flow_ohne_retention"] = {
        "bucket": BUCKET_FLOW,
        "backup1": {"exit": 0, "dauer_s": round(dur1f, 2), "warnungen": warns1f,
                    "locks_current_view": locks1f,
                    "residuum_locks": {"versionen": len(res1f["versionen"]),
                                       "marker": len(res1f["marker"])}},
        "backup2": {"exit": 0, "dauer_s": round(dur2f, 2), "warnungen": warns2f,
                    "locks_current_view": locks2f,
                    "residuum_locks": {"versionen": len(res2f["versionen"]),
                                       "marker": len(res2f["marker"])}},
        "index_nach_backup1": idx1, "index_nach_backup2": idx2,
        "snapshots": snaps_f,
        "delete_lock_version": {"status": 204, "hinweis": "Reste ohne DefaultRetention loeschbar"},
        "check_exit": 0,
    }
    log("C", f"Flow ohne DefaultRetention: backup1 {dur1f:.1f}s, backup2 {dur2f:.1f}s, "
             f"locks/ (view) je leer, Residuum {len(res1f['versionen'])}+{len(res1f['marker'])} "
             f"-> {len(res2f['versionen'])}+{len(res2f['marker'])}, "
             f"DELETE ?versionId -> 204 (loeschbar), check exit 0")

    # --- Phase D: S3-Lifecycle je Prefix ---
    create_bucket(BUCKET_LC, lock_enabled=True)
    st, body = put_lifecycle(BUCKET_LC, lifecycle_rule_days("lockret-lc-locks", "locks/", 1))
    if st != 200:
        raise RuntimeError(f"PUT ?lifecycle Days=1 (lifecycle bucket) -> HTTP {st}: {body[:200]}")
    st, lbody = get_lifecycle(BUCKET_LC)
    if st != 200 or "<Days>1</Days>" not in lbody:
        raise RuntimeError(f"GET ?lifecycle danach unerwartet: HTTP {st}: {lbody[:300]}")
    date_next = next_midnight_utc().strftime("%Y-%m-%dT%H:%M:%S.000Z")
    st_next, body_next = put_lifecycle(BUCKET_LC, lifecycle_rule_date(
        "lockret-lc-date-next", "locks/", date_next))
    date_past = (datetime.now(timezone.utc) - timedelta(days=1)).replace(
        hour=0, minute=0, second=0, microsecond=0).strftime("%Y-%m-%dT%H:%M:%S.000Z")
    st_past, body_past = put_lifecycle(BUCKET_LC, lifecycle_rule_date(
        "lockret-lc-date-past", "locks/", date_past))
    marker_key = f"locks/marker-{TS}"
    lc_marker_wirkung = None
    if st_past == 200:
        put_object(BUCKET_LC, marker_key, b"lifecycle-marker")
        gone = poll_markers([(BUCKET_LC, marker_key)])
        lc_marker_wirkung = gone[f"{BUCKET_LC}/{marker_key}"]
    st_del, _ = delete_lifecycle(BUCKET_LC)
    if st_del != 204:
        raise RuntimeError(f"DELETE ?lifecycle (lifecycle bucket) -> HTTP {st_del}")
    results["lifecycle_rule"] = {
        "bucket": BUCKET_LC,
        "days_rule": {"status": 200, "get_lifecycle": lbody[:400]},
        "date_next_midnight": {"date": date_next, "status": st_next,
                               "body": body_next[:200]},
        "date_past_midnight": {"date": date_past, "status": st_past,
                               "body": body_past[:200]},
        "marker_entfernt_im_pollfenster": lc_marker_wirkung,
        "delete_rule": st_del,
    }
    log("D", f"lifecycle bucket: Days=1 -> 200; Date next ({date_next}) -> {st_next}; "
             f"Date past ({date_past}) -> {st_past}; marker entfernt im Pollfenster: "
             f"{lc_marker_wirkung}")

    st, body = put_lifecycle(BUCKET_COMPLIANCE, lifecycle_rule_days(
        "lockret-lc-locks", "locks/", 1))
    if st != 200:
        raise RuntimeError(f"PUT ?lifecycle Days=1 (COMPLIANCE bucket) -> HTTP {st}: {body[:200]}")
    st_past_c, body_past_c = put_lifecycle(BUCKET_COMPLIANCE, lifecycle_rule_date(
        "lockret-lc-date-past", "locks/", date_past))
    comp_marker_wirkung = None
    comp_marker_retain = None
    if st_past_c == 200:
        put_object(BUCKET_COMPLIANCE, marker_key, b"lifecycle-marker")
        st, rbody = get_retention(BUCKET_COMPLIANCE, marker_key)
        comp_marker_retain = re.search(r"<RetainUntilDate>([^<]+)</RetainUntilDate>", rbody)
        gone = poll_markers([(BUCKET_COMPLIANCE, marker_key)])
        comp_marker_wirkung = gone[f"{BUCKET_COMPLIANCE}/{marker_key}"]
    locks_nach_lc = locks_residue(BUCKET_COMPLIANCE)
    st_del_c, _ = delete_lifecycle(BUCKET_COMPLIANCE)
    results["lifecycle_compliance"] = {
        "days_rule_status": 200,
        "date_past_midnight": {"date": date_past, "status": st_past_c,
                               "body": body_past_c[:200]},
        "marker_entfernt_im_pollfenster": comp_marker_wirkung,
        "marker_retain_until": comp_marker_retain.group(1) if comp_marker_retain else None,
        "residuum_locks_nach_lifecycle": {"versionen": len(locks_nach_lc["versionen"]),
                                          "marker": len(locks_nach_lc["marker"])},
        "delete_rule_status": st_del_c,
    }
    log("D", f"COMPLIANCE bucket: Days=1 -> 200; Date past -> {st_past_c}; "
             f"marker entfernt im Pollfenster: {comp_marker_wirkung}; "
             f"Residuum locks/ danach: {len(locks_nach_lc['versionen'])}+"
             f"{len(locks_nach_lc['marker'])}")

    # --- Phase E: Cleanup (Residuum COMPLIANCE bewusst lassen) ---
    cleanup_own_bucket(BUCKET_FLOW)
    cleanup_own_bucket(BUCKET_LC)
    sample = list_versions(BUCKET_COMPLIANCE)
    objekte = [i for i in sample if not i["delete_marker"]][:3]
    denied = []
    for item in objekte:
        st, body = s3("DELETE", f"/{BUCKET_COMPLIANCE}/{item['key']}",
                      query=f"versionId={item['version_id']}")
        denied.append({"key": item["key"], "status": st})
    st_del_bucket, body_del = s3("DELETE", f"/{BUCKET_COMPLIANCE}")
    results["residuum_compliance"] = {
        "bucket": BUCKET_COMPLIANCE,
        "versionen": len(sample),
        "delete_stichprobe": denied,
        "delete_bucket": {"status": st_del_bucket,
                          "body": body_del.decode(errors="replace")[:200]},
        "hinweis": "bleibt bewusst bis zum Retentionsablauf; Bucket-Name mit Zeitstempel",
    }
    if st_del_bucket != 409:
        raise RuntimeError(f"DELETE bucket (COMPLIANCE) -> HTTP {st_del_bucket}, "
                           f"erwartet 409 (Residuum): {body_del[:200]!r}")
    log("E", f"Residuum {BUCKET_COMPLIANCE}: {len(sample)} Versionen, "
             f"Stichprobe-DELETEs {[d['status'] for d in denied]}, "
             f"DELETE bucket -> {st_del_bucket}")

    shutil.rmtree(CACHE_DIR, ignore_errors=True)
    with open(os.path.join(LAB_DIR, "summary.json"), "w") as f:
        json.dump(results, f, indent=2)
    log("done", "summary.json geschrieben")


if __name__ == "__main__":
    main()
