#!/usr/bin/env python3
"""Qualifikation: Nebenlauf mit mehreren restic-Lock-Objekten (S3, RustFS 1.0.5).

Reproduktionsrezept fuer docs/development/2026-11-15-s3-list-consistency-qualification.md
(Issue #35, offener Punkt 'Nebenlauf mit mehreren Lock-Objekten'). Fuehrt gegen eine
gepinnte RustFS-1.0.5-Instanz (Default 127.0.0.1:9100, Override RUSTFS_QUAL_HOST):

  A) frisches restic-Repo ueber S3 initiieren (TLS, Version 2).
  B) ZWEI Backups synthyetischer Sources GLEICHZEITIG starten; dabei die
     locks/-Objekte per SigV4 pollen: Anzahl beobachteter Lock-Objekte
     (Mehrzahl erwartet) und maximale gleichzeitige Anzahl.
  C) nach beiden Backups: locks/ leer; zwei sofortige snapshots --json
     byte-identisch.
  D) Cleanup: alle Objekte und den Bucket entfernen.

Credentials werden ausschliesslich aus der 0600-Lab-Env-Datei gelesen und niemals
ausgegeben. Lab-Artefakte liegen unter ~/lab/qual-s3-concurrent-locks/.
Synthetische Daten; keine Produktfreigabe.
"""

import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, os.path.expanduser("~/lab/rustfs-lab"))
import sigv4  # noqa: E402  (Lab-Helper, Signatur fuer MinIO-kompatible S3-API)

HOST = os.environ.get("RUSTFS_QUAL_HOST", "127.0.0.1:9100")
CREDS_FILE = os.environ.get(
    "RUSTFS_QUAL_CREDS", os.path.expanduser("~/lab/rustfs-lab/rustfs.env"))
PASS_FILE = os.path.expanduser("~/lab/rustfs-lab/restic.env")
CA = os.path.expanduser("~/lab/rustfs-lab/gen-certs/ca.pem")
RESTIC = os.path.expanduser("~/lab/nativelab/restic-ubos.1")
BUCKET = "qual-nb-ap35"
PREFIX = "qual-nb"
REPO = f"s3:https://{HOST}/{BUCKET}/{PREFIX}"
LAB_DIR = os.path.expanduser("~/lab/qual-s3-concurrent-locks")
MB = 1024 * 1024


def request(method, path, query="", payload=b""):
    creds = load_root_creds()
    return sigv4.request(method, path, query, payload, creds=creds, host=HOST, tls=True)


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


def list_keys(prefix):
    """ListObjectsV2; liefert die Objektschluessel unter dem Prefix."""
    st, body = request("GET", f"/{BUCKET}", query=f"list-type=2&prefix={prefix}")
    if st != 200:
        raise RuntimeError(f"ListObjectsV2 {prefix} -> HTTP {st}: {body[:200]!r}")
    text = body.decode(errors="replace")
    if "<IsTruncated>true</IsTruncated>" in text:
        raise RuntimeError(f"ListObjectsV2 {prefix}: IsTruncated=true nicht erwartet")
    return re.findall(r"<Key>([^<]+)</Key>", text)


def restic_env():
    """Env fuer die gepinnte Engine: S3-Credentials und Passwort aus der Env-Datei."""
    creds = load_root_creds()
    env = dict(os.environ)
    env.update(
        AWS_ACCESS_KEY_ID=creds["RUSTFS_ACCESS_KEY"],
        AWS_SECRET_ACCESS_KEY=creds["RUSTFS_SECRET_KEY"],
        AWS_DEFAULT_REGION="us-east-1",
        RESTIC_CACHE_DIR=CACHE_DIR,
    )
    env.pop("RESTIC_PASSWORD", None)
    return env


def restic(args, out_path=None):
    """Ruft die gepinnte Engine mit S3-Credentials und Passwort aus der Env-Datei auf."""
    cmd = [RESTIC, "-r", REPO, "--password-file", PASS_FILE, "--cacert", CA] + list(args)
    if out_path:
        with open(out_path, "wb") as out:
            return subprocess.run(cmd, stdout=out, stderr=subprocess.PIPE, env=restic_env())
    return subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                          env=restic_env())


def make_source(path, size_mb):
    os.makedirs(path, exist_ok=True)
    for i in range(4):
        with open(os.path.join(path, f"daten-{i}.bin"), "wb") as f:
            f.write(os.urandom(size_mb * MB // 4))
    return path


def main():
    global CACHE_DIR
    os.makedirs(LAB_DIR, exist_ok=True)
    CACHE_DIR = tempfile.mkdtemp(prefix="restic-nb-cache-")
    results = {}
    try:
        # --- A: frisches Repository (Linkvorlauf zuerst) ---
        try:
            for key in list_keys(f"{PREFIX}/"):
                request("DELETE", f"/{BUCKET}/{key}")
            request("DELETE", f"/{BUCKET}")
        except RuntimeError as exc:
            print(f"[A] Linkvorlauf: {exc}")
        st, body = request("PUT", f"/{BUCKET}")
        if st not in (200, 409):
            raise RuntimeError(f"MakeBucket -> HTTP {st}: {body[:200]!r}")
        proc = restic(["init", "--repository-version", "2"])
        if proc.returncode != 0:
            raise RuntimeError(f"init exit {proc.returncode}: "
                               f"{proc.stderr.decode(errors='replace')[:300]}")
        print("[A] init ok")

        # --- B: zwei gleichzeitige Backups mit Lock-Polling ---
        src3 = make_source(os.path.join(LAB_DIR, "src3"), 40)
        src4 = make_source(os.path.join(LAB_DIR, "src4"), 40)
        cmd_base = [RESTIC, "-r", REPO, "--password-file", PASS_FILE, "--cacert", CA]
        env = restic_env()
        procs = {
            "src3": subprocess.Popen(cmd_base + ["backup", src3, "--json"],
                                     env=env, stdout=subprocess.PIPE,
                                     stderr=subprocess.PIPE),
            "src4": subprocess.Popen(cmd_base + ["backup", src4, "--json"],
                                     env=env, stdout=subprocess.PIPE,
                                     stderr=subprocess.PIPE),
        }
        t_start = time.monotonic()
        seen = set()
        max_concurrent = 0
        polls = 0
        while any(p.poll() is None for p in procs.values()):
            keys = list_keys(f"{PREFIX}/locks/")
            polls += 1
            seen.update(keys)
            max_concurrent = max(max_concurrent, len(keys))
            time.sleep(0.05)
        dauer = time.monotonic() - t_start
        for name, proc in procs.items():
            if proc.returncode != 0:
                raise RuntimeError(f"backup {name} exit {proc.returncode}: "
                                   f"{proc.stderr.read().decode(errors='replace')[:300]}")
        results["nebenlauf"] = {
            "beobachtete_lock_objekte": sorted(seen),
            "anzahl_distinct": len(seen),
            "max_gleichzeitig": max_concurrent,
            "polls": polls,
            "dauer_s": round(dauer, 2),
        }
        print(f"[B] zwei gleichzeitige Backups ok ({dauer:.1f}s, {polls} Polls): "
              f"{len(seen)} Lock-Objekte beobachtet, max gleichzeitig {max_concurrent}")

        # --- C: locks/ leer, snapshots byte-identisch ---
        for _ in range(120):
            if not list_keys(f"{PREFIX}/locks/"):
                break
            time.sleep(0.5)
        rest = list_keys(f"{PREFIX}/locks/")
        if rest:
            raise RuntimeError(f"locks/ nach beiden Backups nicht leer: {rest}")
        results["locks_leer_nachlauf"] = True
        snaps = []
        for i in (1, 2):
            p = os.path.join(LAB_DIR, f"snapshots-nb-{i}.json")
            proc = restic(["snapshots", "--json"], out_path=p)
            if proc.returncode != 0:
                raise RuntimeError(f"snapshots exit {proc.returncode}")
            snaps.append(open(p, "rb").read())
        ident = snaps[0] == snaps[1]
        if not ident:
            raise RuntimeError("zwei sofortige snapshots --json nicht byte-identisch")
        results["snapshots_byte_identisch"] = {
            "identisch": True,
            "sha256": hashlib.sha256(snaps[0]).hexdigest(),
            "anzahl_snapshots": len(json.loads(snaps[0])),
        }
        print(f"[C] locks/ leer; snapshots x2 byte-identisch "
              f"({len(json.loads(snaps[0]))} Snapshots)")

        with open(os.path.join(LAB_DIR, "summary.json"), "w") as f:
            json.dump(results, f, indent=2)
        print("[done] summary.json geschrieben")
    finally:
        # --- D: Cleanup ---
        try:
            for key in list_keys(f"{PREFIX}/"):
                request("DELETE", f"/{BUCKET}/{key}")
            request("DELETE", f"/{BUCKET}")
            print("[D] Cleanup: Objekte und Bucket entfernt")
        except Exception as exc:  # noqa: BLE001 (Cleanup darf keinen Lauf verhindern)
            print(f"[D] Cleanup unvollstaendig: {exc}")


if __name__ == "__main__":
    main()
