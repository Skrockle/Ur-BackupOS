#!/usr/bin/env python3
"""Qualifikation: S3-Listenkonsistenz und Lock-Mapping (RustFS 1.0.5, restic 0.19.1).

Reproduktionsrezept fuer docs/development/2026-11-15-s3-list-consistency-qualification.md
(Issue #35). Fuehrt gegen die VM-Instanz RustFS 1.0.5 (SSH-Tunnel 127.0.0.1:19110):

  A) frisches restic-Repo ueber S3 initiieren; `cat config` und `snapshots --json`
     (zweimal) sichern.
  B) Backup eines synthetischen Sources mit PARALLELLEM Polling der locks/-Objekte
     per SigV4 (Namenslayout und Lebenszyklus dokumentieren).
  C) zwei sofort aufeinanderfolgende `restic snapshots --json`-Aufrufe -> byte-identisch?
  D) zweites Backup mit SIGSTOP-Fenster: Lock-Objekte deterministisch aufzaehlen,
     `--no-lock`-Differenzierung, danach erneut zwei sofortige Aufrufe.
  E) `--no-lock`-Vergleich am Endstand.

Credentials werden ausschliesslich aus der 0600-Lab-Env-Datei gelesen und niemals
ausgegeben. Lab-Artefakte liegen unter ~/lab/qual-list-consistency/. Synthetische
Daten; keine Produktfreigabe.
"""

import hashlib
import json
import os
import re
import signal
import ssl
import subprocess
import sys
import threading
import time

sys.path.insert(0, os.path.expanduser("~/lab/rustfs-lab"))
import sigv4  # noqa: E402  (Lab-Helper, Signatur fuer MinIO-kompatible S3-API)

HOST = "127.0.0.1:19110"
BUCKET = "qual-list-consistency-ap35"
PREFIX = "qual-lc"
REPO = f"s3:https://{HOST}/{BUCKET}/{PREFIX}"
ENV_FILE = os.path.expanduser("~/lab/s3-adapterlauf.env")
CA = os.path.expanduser("~/lab/rustfs-lab/gen-certs/ca.pem")
RESTIC = os.path.expanduser("~/lab/nativelab/restic-ubos.1")
LAB_DIR = os.path.expanduser("~/lab/qual-list-consistency")
SRC_DIR = os.path.join(LAB_DIR, "src")
MB = 1024 * 1024


def load_adapter_creds():
    """Liest URBACKUPOS_S3_ADAPTER_ACCESS_KEY/SECRET_KEY; gibt niemals Werte aus."""
    creds = {}
    with open(ENV_FILE) as f:
        for line in f:
            if "=" in line:
                k, v = line.strip().split("=", 1)
                creds[k] = v
    return {
        "RUSTFS_ACCESS_KEY": creds["URBACKUPOS_S3_ADAPTER_ACCESS_KEY"],
        "RUSTFS_SECRET_KEY": creds["URBACKUPOS_S3_ADAPTER_SECRET_KEY"],
    }


CREDS = load_adapter_creds()
sigv4.ssl_ctx = lambda: ssl.create_default_context(cafile=CA)


def s3(method, url_path, query=""):
    st, body = sigv4.request(method, url_path, query=query, creds=CREDS, host=HOST, tls=True)
    return st, body


def list_keys(prefix):
    """ListObjectsV2; liefert die Objektschluessel unter dem Prefix."""
    st, body = s3("GET", f"/{BUCKET}", query=f"list-type=2&prefix={prefix}")
    if st != 200:
        raise RuntimeError(f"ListObjectsV2 {prefix} -> HTTP {st}: {body[:200]!r}")
    text = body.decode(errors="replace")
    if "<IsTruncated>true</IsTruncated>" in text:
        raise RuntimeError(f"ListObjectsV2 {prefix}: IsTruncated=true nicht erwartet")
    return re.findall(r"<Key>([^<]+)</Key>", text)


def restic(args, out_path=None):
    """Ruft die gepinnte Engine mit S3-Credentials aus der Env-Datei auf."""
    env = dict(os.environ)
    env.update(
        AWS_ACCESS_KEY_ID=CREDS["RUSTFS_ACCESS_KEY"],
        AWS_SECRET_ACCESS_KEY=CREDS["RUSTFS_SECRET_KEY"],
        AWS_DEFAULT_REGION="us-east-1",
    )
    cmd = [RESTIC, "--repo", REPO, "--password-file", PW_FILE, "--cacert", CA] + list(args)
    if out_path:
        with open(out_path, "wb") as out:
            proc = subprocess.run(cmd, stdout=out, stderr=subprocess.PIPE, env=env)
        return proc
    return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, env=env)


def start_backup(out_path):
    """Startet `restic backup` im Hintergrund (Popen) fuer das SIGSTOP-Fenster."""
    env = dict(os.environ)
    env.update(
        AWS_ACCESS_KEY_ID=CREDS["RUSTFS_ACCESS_KEY"],
        AWS_SECRET_ACCESS_KEY=CREDS["RUSTFS_SECRET_KEY"],
        AWS_DEFAULT_REGION="us-east-1",
    )
    cmd = [RESTIC, "--repo", REPO, "--password-file", PW_FILE, "--cacert", CA, "backup", SRC_DIR]
    with open(out_path, "wb") as out:
        return subprocess.Popen(cmd, stdout=out, stderr=subprocess.STDOUT, env=env)


def delete_prefix():
    """Raeumt NUR den eigenen Bucket-Prefix ab (Rerun); keine Wildcards auf fremde Buckets."""
    st, body = s3("GET", f"/{BUCKET}", query=f"list-type=2&prefix={PREFIX}/")
    if st != 200:
        raise RuntimeError(f"ListObjectsV2 vor Aufraeumen -> HTTP {st}")
    for key in re.findall(r"<Key>([^<]+)</Key>", body.decode(errors="replace")):
        st, _ = s3("DELETE", f"/{BUCKET}/{key}")
        if st not in (204, 404):
            raise RuntimeError(f"DELETE {key} -> HTTP {st}")


def save_snapshots(tag):
    """Zwei sofort aufeinanderfolgende `snapshots --json`-Aufrufe; Bytes und Hashes."""
    paths = []
    for i in (1, 2):
        p = os.path.join(LAB_DIR, f"snapshots-{tag}-{i}.json")
        proc = restic(["snapshots", "--json"], out_path=p)
        if proc.returncode != 0:
            raise RuntimeError(f"snapshots {tag}.{i} exit {proc.returncode}: {proc.stderr.decode()[:300]}")
        paths.append(p)
    b1 = open(paths[0], "rb").read()
    b2 = open(paths[1], "rb").read()
    return {
        "tag": tag,
        "files": paths,
        "sha256": [hashlib.sha256(b1).hexdigest(), hashlib.sha256(b2).hexdigest()],
        "bytes": [len(b1), len(b2)],
        "byte_identisch": b1 == b2,
    }


def poll_locks(stop_event, observations, interval=0.02):
    """POLLT locks/ in einer Schleife; protokolliert jede Nichtleer-Beobachtung."""
    while not stop_event.is_set():
        try:
            keys = list_keys(f"{PREFIX}/locks/")
        except Exception as e:  # Tunnel/Server kurz nicht erreichbar: als Beobachtung werten
            observations.append({"t": round(time.monotonic() - T0, 3), "error": str(e)[:120]})
            time.sleep(interval)
            continue
        if keys:
            observations.append({"t": round(time.monotonic() - T0, 3), "keys": sorted(keys)})
        time.sleep(interval)


def write_jsonl(name, rows):
    with open(os.path.join(LAB_DIR, name), "w") as f:
        for row in rows:
            f.write(json.dumps(row) + "\n")


def make_source(files_spec):
    os.makedirs(SRC_DIR, exist_ok=True)
    for name, size_mb in files_spec:
        path = os.path.join(SRC_DIR, name)
        with open(path, "wb") as f:
            for _ in range(size_mb):
                f.write(os.urandom(MB))


def drain_locks(timeout_s=3.0):
    """Nachlauf: bis locks/ leer ist weiterpollen (Abgleich, kein stiller Abschluss)."""
    deadline = time.monotonic() + timeout_s
    while time.monotonic() < deadline:
        if not list_keys(f"{PREFIX}/locks/"):
            return []
        time.sleep(0.02)
    return list_keys(f"{PREFIX}/locks/")


T0 = time.monotonic()
PW_FILE = os.path.join(LAB_DIR, "repo-pass")


def main():
    os.makedirs(LAB_DIR, exist_ok=True)
    results = {}

    # --- Setup: eigener Bucket (409 toleriert), frisches Passwort (0600) ---
    st, body = s3("PUT", f"/{BUCKET}")
    print(f"[setup] CreateBucket {BUCKET} -> HTTP {st}" + (" (existiert bereits)" if st == 409 else ""))
    if st not in (200, 409):
        raise RuntimeError(f"CreateBucket fehlgeschlagen: {body[:300]!r}")
    if not os.path.exists(PW_FILE):
        fd = os.open(PW_FILE, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "wb") as f:
            f.write(os.urandom(32).hex().encode() + b"\n")
    os.chmod(PW_FILE, 0o600)

    # --- Phase A: eigenes Prefix abraeumen (Rerun), init, cat config, snapshots (leer, zweimal) ---
    delete_prefix()
    proc = restic(["init", "--repository-version", "2"], out_path=os.path.join(LAB_DIR, "init.out"))
    print(f"[A] init exit {proc.returncode}")
    if proc.returncode != 0:
        raise RuntimeError("init fehlgeschlagen; kein Lauf in ein bestehendes Repo")
    cfg = os.path.join(LAB_DIR, "config.bin")
    proc = restic(["cat", "config"], out_path=cfg)
    if proc.returncode != 0:
        raise RuntimeError(f"cat config exit {proc.returncode}: {proc.stderr.decode()[:300]}")
    cfg_bytes = open(cfg, "rb").read()
    results["config"] = {
        "sha256": hashlib.sha256(cfg_bytes).hexdigest(),
        "bytes": len(cfg_bytes),
    }
    results["snapshots_leer"] = save_snapshots("leer")
    r = results["snapshots_leer"]
    print(f"[A] snapshots (leer) byte-identisch: {r['byte_identisch']}"
          f"  sha256={r['sha256'][0][:16]}... bytes={r['bytes'][0]}")

    # --- Phase B: Backup 1 mit parallelem Lock-Polling ---
    make_source([("notizen.txt", 0), ("protokoll.txt", 0), ("gross1.bin", 48)])
    with open(os.path.join(SRC_DIR, "notizen.txt"), "w") as f:
        f.write("Qualifikation Listenkonsistenz/Lock-Mapping (#35)\n" * 40)
    with open(os.path.join(SRC_DIR, "protokoll.txt"), "w") as f:
        f.write("synthetischer Inhalt\n" * 120)

    stop = threading.Event()
    observations = []
    poller = threading.Thread(target=poll_locks, args=(stop, observations), daemon=True)
    poller.start()
    b1_log = os.path.join(LAB_DIR, "backup1.log")
    t_start = time.monotonic()
    proc = restic(["backup", SRC_DIR], out_path=b1_log)
    dur1 = time.monotonic() - t_start
    stop.set()
    poller.join()
    if proc.returncode != 0:
        raise RuntimeError(f"backup 1 exit {proc.returncode}: {proc.stderr.decode()[:300]}")
    rest1 = drain_locks()
    seen_keys = sorted({k for row in observations for k in row.get("keys", [])})
    results["backup1"] = {
        "dauer_s": round(dur1, 2),
        "polls": len(observations),
        "nichtleer_beobachtungen": len([r_ for r_ in observations if "keys" in r_]),
        "lock_namen": seen_keys,
        "locks_nachlauf": rest1,
    }
    write_jsonl("locks-backup1.jsonl", observations)
    print(f"[B] backup1 {dur1:.1f}s, {len(observations)} Polls, "
          f"{results['backup1']['nichtleer_beobachtungen']} nichtleer, locks nachher={rest1}")

    # --- Phase C: zwei sofortige snapshots --json nach Backup 1 ---
    results["snapshots_nach_backup1"] = save_snapshots("nach1")
    r = results["snapshots_nach_backup1"]
    print(f"[C] snapshots x2 byte-identisch: {r['byte_identisch']}  sha256={r['sha256'][0][:16]}...")

    # --- Phase D: Backup 2 mit SIGSTOP-Fenster ---
    with open(os.path.join(SRC_DIR, "gross1.bin"), "ab") as f:
        f.write(os.urandom(4 * MB))
    make_source([("gross2.bin", 48)])
    b2_log = os.path.join(LAB_DIR, "backup2.log")
    t_start = time.monotonic()
    proc = start_backup(b2_log)
    time.sleep(1.0)
    if proc.poll() is not None:
        raise RuntimeError(f"backup 2 vor SIGSTOP beendet (exit {proc.returncode}) - Fenster verpasst")
    os.kill(proc.pid, signal.SIGSTOP)
    dur_stop = time.monotonic() - t_start

    window = {}
    keys_stopped = list_keys(f"{PREFIX}/locks/")
    window["locks_waehrend_stopp"] = sorted(keys_stopped)
    # Vollstaendiges Repo-Layout am angehaltenen Stand dokumentieren
    st, body = s3("GET", f"/{BUCKET}", query=f"list-type=2&prefix={PREFIX}/")
    window["repo_layout_stopp"] = sorted(re.findall(r"<Key>([^<]+)</Key>", body.decode(errors="replace")))
    # --no-lock-Differenzierung: kein neues Lock-Objekt
    proc2 = restic(["snapshots", "--json", "--no-lock"], out_path=os.path.join(LAB_DIR, "snapshots-nolock-stopp.json"))
    if proc2.returncode != 0:
        raise RuntimeError(f"snapshots --no-lock exit {proc2.returncode}: {proc2.stderr.decode()[:300]}")
    window["locks_nach_no_lock"] = sorted(list_keys(f"{PREFIX}/locks/"))
    # mit Lock: Netto 0 (erzeugt und entfernt sein Leselock)
    proc2 = restic(["snapshots", "--json"], out_path=os.path.join(LAB_DIR, "snapshots-mitlock-stopp.json"))
    if proc2.returncode != 0:
        raise RuntimeError(f"snapshots (mit Lock) exit {proc2.returncode}: {proc2.stderr.decode()[:300]}")
    window["locks_nach_mit_lock"] = sorted(list_keys(f"{PREFIX}/locks/"))
    os.kill(proc.pid, signal.SIGCONT)
    proc.wait()
    dur2 = time.monotonic() - t_start
    if proc.returncode != 0:
        raise RuntimeError(f"backup 2 exit {proc.returncode}: {open(b2_log).read()[:300]}")
    window["locks_nach_backup2"] = drain_locks()
    window["dauer_s"] = round(dur2, 2)
    window["stopp_nach_s"] = round(dur_stop, 2)
    results["backup2"] = window
    print(f"[D] backup2 {dur2:.1f}s (SIGSTOP bei {dur_stop:.1f}s): "
          f"{len(window['locks_waehrend_stopp'])} Lock(s), nach --no-lock={len(window['locks_nach_no_lock'])}, "
          f"nach mit-Lock={len(window['locks_nach_mit_lock'])}, nach Backup={window['locks_nach_backup2']}")

    # --- Phase C/D: zwei sofortige Aufrufe nach Backup 2 ---
    results["snapshots_nach_backup2"] = save_snapshots("nach2")
    r = results["snapshots_nach_backup2"]
    print(f"[D] snapshots x2 nach backup2 byte-identisch: {r['byte_identisch']}  sha256={r['sha256'][0][:16]}...")

    # --- Phase E: --no-lock-Vergleich am Endstand ---
    nolock = os.path.join(LAB_DIR, "snapshots-nolock-ende.json")
    proc = restic(["snapshots", "--json", "--no-lock"], out_path=nolock)
    if proc.returncode != 0:
        raise RuntimeError(f"snapshots --no-lock (Ende) exit {proc.returncode}")
    d_bytes = open(os.path.join(LAB_DIR, "snapshots-nach2-1.json"), "rb").read()
    e_bytes = open(nolock, "rb").read()
    results["no_lock_vergleich"] = {
        "sha256_nolock": hashlib.sha256(e_bytes).hexdigest(),
        "identisch_mit_mit_lock": d_bytes == e_bytes,
    }
    print(f"[E] --no-lock am Endstand identisch mit mit-Lock: {results['no_lock_vergleich']['identisch_mit_mit_lock']}")

    with open(os.path.join(LAB_DIR, "summary.json"), "w") as f:
        json.dump(results, f, indent=2)
    print("[done] summary.json geschrieben")


if __name__ == "__main__":
    main()
