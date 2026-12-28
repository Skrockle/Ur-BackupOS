"""Produktnutzlast des Appliance-Images bauen und pruefen (#33, AP19).

  appliance_payload.py build  --repo <checkout> --out <neues-verzeichnis>
                              [--restic <datei>] [--rustfs <datei>]
  appliance_payload.py verify <verzeichnis>

`build` uebersetzt die Ur-BackupOS-Komponenten der Appliance aus dem Checkout
(linux/amd64, CGO aus, -trimpath, VCS-Stempel) und uebernimmt optional die
Engines restic und RustFS, aber nur, wenn Groesse und SHA-256 exakt dem
gepinnten Profil in deploy/backends entsprechen. Danach liegt im Verzeichnis
genau eine Datei je Eintrag und `payload.json` (kanonisch, ohne Zeitstempel).

`verify` prueft read-only, dass das Verzeichnis exakt die Eintraege des
Manifests enthaelt (nichts fehlt, nichts zusaetzlich, keine Symlinks) und
Groesse und SHA-256 jeder Datei stimmen. build-image.sh ruft es vor dem
Einbau auf.
"""
import argparse
import hashlib
import json
import os
import re
import stat
import subprocess
import sys

MANIFEST = "payload.json"
FORMAT = 1
# Komponenten der Appliance. Der Agent laeuft dort nicht; die Weboberflaeche gibt
# ihn mit restic und Launcher desselben Stands an die Rechner aus. Zeuge und
# Release-Werkzeug gehoeren auf andere Rechner und bleiben draussen.
COMPONENTS = (
    "urbackupos-agent",
    "urbackupos-check",
    "urbackupos-config",
    "urbackupos-console",
    "urbackupos-disks",
    "urbackupos-firewall",
    "urbackupos-host",
    "urbackupos-journal",
    "urbackupos-mdns",
    "urbackupos-network",
    "urbackupos-pool",
    "urbackupos-pool-source",
    "urbackupos-power",
    "urbackupos-quota",
    "urbackupos-server",
    "urbackupos-source-exec",
    "urbackupos-storage",
    "urbackupos-sysupdate",
)
ENGINES = ("restic", "rustfs")
NAME = re.compile(r"[a-z][a-z0-9-]{0,63}")
COMMIT = re.compile(r"[0-9a-f]{40}")
DIGEST = re.compile(r"[0-9a-f]{64}")


class PayloadError(Exception):
    pass


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def engine_pins(repo):
    """Liest die gepinnten Engine-Digests (restic aus profiles.json, RustFS aus dem aktiven Pin)."""
    backends = os.path.join(repo, "deploy", "backends")
    with open(os.path.join(backends, "profiles.json"), encoding="utf-8") as f:
        profiles = json.load(f)["profiles"]
    restic = [p for p in profiles if p.get("name") == "restic"]
    if len(restic) != 1:
        raise PayloadError("profiles.json: genau ein restic-Profil erwartet")
    with open(os.path.join(backends, "rustfs-active.conf"), encoding="utf-8") as f:
        active = f.read().strip()
    if not re.fullmatch(r"rustfs-[0-9.]+-ubos\.[0-9]+", active):
        raise PayloadError("rustfs-active.conf: ungueltiger Pin")
    with open(os.path.join(backends, active + ".json"), encoding="utf-8") as f:
        rustfs = json.load(f)
    pins = {}
    for name, pin in (("restic", restic[0]), ("rustfs", rustfs)):
        digest, size = pin.get("binary_sha256"), pin.get("binary_bytes")
        if not isinstance(digest, str) or not DIGEST.fullmatch(digest) or not isinstance(size, int) or size < 1:
            raise PayloadError(f"{name}: Pin ohne gueltigen Binaer-Digest")
        pins[name] = {"profile": pin["profile"], "sha256": digest, "bytes": size}
    return pins


def canonical(manifest):
    return (json.dumps(manifest, sort_keys=True, indent=2, ensure_ascii=True) + "\n").encode()


def check_manifest(manifest):
    if not isinstance(manifest, dict) or set(manifest) != {"format", "source_commit", "files"}:
        raise PayloadError("Manifest: unerwartete Felder")
    if manifest["format"] != FORMAT:
        raise PayloadError("Manifest: unbekanntes Format")
    if not isinstance(manifest["source_commit"], str) or not COMMIT.fullmatch(manifest["source_commit"]):
        raise PayloadError("Manifest: ungueltiger Quellcommit")
    files = manifest["files"]
    if not isinstance(files, list) or not files:
        raise PayloadError("Manifest: keine Dateien")
    names = []
    for entry in files:
        if not isinstance(entry, dict) or set(entry) - {"name", "kind", "sha256", "bytes", "profile"}:
            raise PayloadError("Manifest: ungueltiger Eintrag")
        name, kind = entry.get("name"), entry.get("kind")
        if not isinstance(name, str) or not NAME.fullmatch(name) or name == MANIFEST:
            raise PayloadError("Manifest: ungueltiger Name")
        if kind == "component":
            if name not in COMPONENTS or "profile" in entry:
                raise PayloadError(f"Manifest: unbekannte Komponente {name}")
        elif kind == "engine":
            if name not in ENGINES or not isinstance(entry.get("profile"), str):
                raise PayloadError(f"Manifest: unbekannte Engine {name}")
        else:
            raise PayloadError("Manifest: unbekannte Art")
        if not isinstance(entry.get("sha256"), str) or not DIGEST.fullmatch(entry["sha256"]):
            raise PayloadError("Manifest: ungueltiger Digest")
        if not isinstance(entry.get("bytes"), int) or entry["bytes"] < 1:
            raise PayloadError("Manifest: ungueltige Groesse")
        names.append(name)
    if names != sorted(names) or len(set(names)) != len(names):
        raise PayloadError("Manifest: Namen nicht sortiert oder doppelt")
    if set(COMPONENTS) - set(names):
        raise PayloadError("Manifest: Komponenten fehlen: " + ", ".join(sorted(set(COMPONENTS) - set(names))))


def verify(directory):
    """Prueft das Verzeichnis gegen payload.json und gibt das Manifest zurueck."""
    if not os.path.isabs(directory):
        raise PayloadError("Verzeichnis muss absolut sein")
    path = os.path.join(directory, MANIFEST)
    info = os.lstat(path)
    if not stat.S_ISREG(info.st_mode) or info.st_size > 64 << 10:
        raise PayloadError("payload.json fehlt oder ist keine Datei")
    with open(path, "rb") as f:
        raw = f.read()
    manifest = json.loads(raw)
    check_manifest(manifest)
    if canonical(manifest) != raw:
        raise PayloadError("payload.json ist nicht kanonisch")
    want = {e["name"]: e for e in manifest["files"]}
    have = set(os.listdir(directory)) - {MANIFEST}
    if have != set(want):
        raise PayloadError("Nutzlast weicht vom Manifest ab: fehlt %s, zuviel %s"
                           % (sorted(set(want) - have), sorted(have - set(want))))
    for name, entry in want.items():
        file = os.path.join(directory, name)
        info = os.lstat(file)
        if not stat.S_ISREG(info.st_mode) or info.st_size != entry["bytes"]:
            raise PayloadError(f"{name}: keine regulaere Datei oder falsche Groesse")
        if sha256_file(file) != entry["sha256"]:
            raise PayloadError(f"{name}: SHA-256 passt nicht")
    return manifest


def copy_engine(source, target, pin):
    info = os.lstat(source)
    if not stat.S_ISREG(info.st_mode) or info.st_size != pin["bytes"]:
        raise PayloadError(f"{os.path.basename(target)}: Groesse passt nicht zum Pin {pin['profile']}")
    h = hashlib.sha256()
    with open(source, "rb") as src, open(target, "xb") as dst:
        for chunk in iter(lambda: src.read(1 << 20), b""):
            h.update(chunk)
            dst.write(chunk)
    if h.hexdigest() != pin["sha256"]:
        os.unlink(target)
        raise PayloadError(f"{os.path.basename(target)}: SHA-256 passt nicht zum Pin {pin['profile']}")


def build(repo, out, engines, go="go"):
    if not os.path.isabs(out) or not os.path.isabs(repo):
        raise PayloadError("Pfade muessen absolut sein")
    commit = subprocess.run(["git", "-C", repo, "rev-parse", "HEAD"], check=True,
                            capture_output=True, text=True).stdout.strip()
    dirty = subprocess.run(["git", "-C", repo, "status", "--porcelain"],
                           check=True, capture_output=True, text=True).stdout.strip()
    if dirty:
        raise PayloadError("Checkout hat uncommittete oder unversionierte Dateien; die Nutzlast muss zu einem Commit passen")
    pins = engine_pins(repo) if engines else {}
    os.mkdir(out, 0o755)
    with open(os.path.join(repo, ".go-version"), encoding="utf-8") as f:
        toolchain = "go" + f.read().strip()
    env = dict(os.environ, GOTOOLCHAIN=toolchain, CGO_ENABLED="0", GOOS="linux", GOARCH="amd64", GOFLAGS="")
    files = []
    for name in COMPONENTS:
        target = os.path.join(out, name)
        subprocess.run([go, "build", "-trimpath", "-buildvcs=true", "-o", target, "./cmd/" + name],
                       cwd=repo, env=env, check=True)
        files.append({"name": name, "kind": "component", "sha256": sha256_file(target),
                      "bytes": os.path.getsize(target)})
    for name in sorted(engines):
        target = os.path.join(out, name)
        copy_engine(engines[name], target, pins[name])
        os.chmod(target, 0o755)
        files.append({"name": name, "kind": "engine", "profile": pins[name]["profile"],
                      "sha256": pins[name]["sha256"], "bytes": pins[name]["bytes"]})
    files.sort(key=lambda e: e["name"])
    manifest = {"format": FORMAT, "source_commit": commit, "files": files}
    check_manifest(manifest)
    with open(os.path.join(out, MANIFEST), "xb") as f:
        f.write(canonical(manifest))
    return manifest


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    sub = parser.add_subparsers(dest="command", required=True)
    b = sub.add_parser("build")
    b.add_argument("--repo", required=True)
    b.add_argument("--out", required=True)
    for engine in ENGINES:
        b.add_argument("--" + engine)
    v = sub.add_parser("verify")
    v.add_argument("directory")
    args = parser.parse_args(argv)
    try:
        if args.command == "build":
            engines = {e: getattr(args, e) for e in ENGINES if getattr(args, e)}
            manifest = build(os.path.abspath(args.repo), args.out, engines)
        else:
            manifest = verify(args.directory)
    except (PayloadError, OSError, ValueError, subprocess.CalledProcessError) as err:
        print(f"appliance_payload: {err}", file=sys.stderr)
        return 1
    json.dump({"source_commit": manifest["source_commit"],
               "files": [e["name"] for e in manifest["files"]], "verified": True}, sys.stdout)
    print()
    return 0


if __name__ == "__main__":
    sys.exit(main())
