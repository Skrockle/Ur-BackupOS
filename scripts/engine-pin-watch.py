#!/usr/bin/env python3
"""Engine-Pin-Watcher: erkennt neue Upstream-Releases einer gepinnten Engine.

Prueft die gepinnte rustfs-Version in deploy/backends gegen das neueste
GitHub-Release von rustfs/rustfs. Bei einer neueren Version laedt der Watcher
die veroeffentlichten Summen und Assets, verifiziert Zip-Digests gegen beide
Summendateien und den SLSA-Provenanz-Subject, berechnet den Binary-Digest und
schreibt einen Entwurf des Pin-Manifests sowie einen PR-Text.

Der Watcher veroeffentlicht nichts selbst: Branch, Commit und Pull Request
erfolgt durch den Aufrufer (Workflow). Jede Pin-Hebung bleibt an die
Qualifikation gebunden; RustFS-Releases haben unsignierte Summen (dokumentiertes
Restrisiko, Herkunftsstufe niedriger als die GPG-Kette der Go-Engines).

Ausgangszustand wird in <out>/state geschrieben:
  up-to-date  - gepinnte Version ist aktuell
  update      - neuer Vorschlag in <out>/rustfs-<version>-ubos.1.json und <out>/pr-body.md
"""
import argparse
import hashlib
import json
import re
import sys
import tempfile
import urllib.request
import zipfile
from pathlib import Path

API = "https://api.github.com/repos/rustfs/rustfs"
ASSETS = "https://github.com/rustfs/rustfs/releases/download"
ZIP_NAME = "rustfs-linux-x86_64-gnu-v{version}.zip"
MAX_ZIP_BYTES = 1024 * 1024 * 1024


def fail(message):
    raise SystemExit(f"engine-pin-watch: {message}")


def fetch(url, limit):
    with urllib.request.urlopen(url, timeout=120) as response:  # noqa: S310 - HTTPS, Verifikation aktiv
        data = response.read(limit + 1)
    if len(data) > limit:
        fail(f"Antwort ueberschreitet ihr Budget: {url}")
    return data


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def sha512(data):
    return hashlib.sha512(data).hexdigest()


def version_key(version):
    parts = version.split(".")
    if len(parts) != 3 or not all(re.fullmatch(r"[0-9]+", p) for p in parts):
        fail(f"ungueltige Version: {version}")
    return tuple(int(p) for p in parts)


def pinned_version(backends):
    versions = []
    for path in sorted(backends.glob("rustfs-*.json")):
        try:
            manifest = json.loads(path.read_text())
        except (OSError, ValueError) as e:
            fail(f"Pin-Manifest unlesbar: {path.name}: {e}")
        version = manifest.get("upstream_version", "")
        if re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
            versions.append(version)
    if not versions:
        fail("kein gueltiges rustfs-Pin-Manifest gefunden")
    return max(versions, key=version_key)


def latest_release():
    body = json.loads(fetch(f"{API}/releases/latest", 4 << 20))
    tag = body.get("tag_name", "")
    version = tag[1:] if tag.startswith("v") else tag
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
        fail(f"Release-Tag ohne gueltige Versionsform: {tag}")
    assets = {a.get("name"): a.get("browser_download_url") for a in body.get("assets", [])}
    return version, assets


def sum_entry(sums_text, wanted):
    for line in sums_text.decode().splitlines():
        parts = line.split()
        if len(parts) == 2 and parts[1].lstrip("*") == wanted:
            return parts[0]
    fail(f"Asset in Summendatei nicht gefunden: {wanted}")


def build_manifest(version, assets, sums256, sums512, provenance, binary, binary_path):
    zip_name = ZIP_NAME.format(version=version)
    manifest = {
        "format": 1,
        "status": "development-only",
        "name": "rustfs",
        "upstream_version": version,
        "profile": f"rustfs-{version}-ubos.1",
        "platform": "linux/amd64",
        "distribution": "release-binary",
        "asset_url": assets[zip_name],
        "zip_sha256": sha256(binary_path),
        "zip_sha512": sha512(binary_path),
        "sha256_sums_url": assets["SHA256SUMS"],
        "sha512_sums_url": assets["SHA512SUMS"],
        "sums_signature": "keine signierten Summen; Herkunftsstufe niedriger als die GPG-Kette der Go-Engines, Restrisiko dokumentiert",
        "provenance": {
            "predicate_type": "https://slsa.dev/provenance/v1 (in-toto Statement v1, unsigniert)",
            "file": f"rustfs-{version}.provenance.json",
            "git_commit": provenance["git_commit"],
            "builder": provenance["builder"],
            "subject_digest_match": True,
        },
        "binary_sha256": sha256(binary),
        "binary_bytes": len(binary),
        "binary_note": "rustfs aus dem gegen die Summen geprueften Zip; SHA256 vor Ausfuehrung gegen dieses Feld pruefen",
        "sbom_url": assets[f"rustfs-{version}.sbom.cdx.json"],
        "notes": f"Automatisch vom Engine-Pin-Watcher vorgeschlagen (Nachweis im Workflow-Lauf). Vor jeder Nutzung: Qualifikation der Speicherpfade (Ersatz/Heal, Pool-Erweiterung/Rebalance), Schwachstellenpruefung und Pin-Hebung durch Review. Der bisherige Pin bleibt bis zur Abnahme aktiv.",
    }
    return manifest


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--backends", type=Path, default=Path("deploy/backends"))
    parser.add_argument("--out", type=Path, required=True)
    args = parser.parse_args()

    args.out.mkdir(parents=True, exist_ok=True)
    pinned = pinned_version(args.backends)
    latest, assets = latest_release()
    if version_key(latest) <= version_key(pinned):
        (args.out / "state").write_text("up-to-date\n")
        print(f"engine-pin-watch: gepinnte Version {pinned} ist aktuell")
        return 0

    zip_name = ZIP_NAME.format(version=latest)
    for required in (zip_name, "SHA256SUMS", "SHA512SUMS", f"rustfs-{latest}.provenance.json", f"rustfs-{latest}.sbom.cdx.json"):
        if required not in assets:
            fail(f"erforderliches Release-Asset fehlt: {required}")

    sums256 = fetch(assets["SHA256SUMS"], 8 << 20)
    sums512 = fetch(assets["SHA512SUMS"], 16 << 20)
    expected_zip_sha256 = sum_entry(sums256, zip_name)
    expected_zip_sha512 = sum_entry(sums512, zip_name)

    prov_raw = fetch(assets[f"rustfs-{latest}.provenance.json"], 8 << 20)
    provenance = json.loads(prov_raw)
    subjects = provenance.get("subject", [])
    subject = next((s for s in subjects if s.get("name") == zip_name), None)
    if subject is None:
        fail("Provenanz-Subject ohne das gepinnte Zip")
    subject_digest = subject.get("digest", {}).get("sha256", "")
    if not re.fullmatch(r"[0-9a-f]{64}", subject_digest):
        fail("Provenanz-Subject-Digest ungueltig")
    # SLSA-Provenanz v1: Quellcommit und Builder liegen im Praedikat.
    predicate = provenance.get("predicate", {})
    build_definition = predicate.get("buildDefinition", {})
    dependencies = build_definition.get("resolvedDependencies", [])
    repo = next((d for d in dependencies if "github.com/rustfs/rustfs" in str(d.get("uri", ""))), None)
    git_commit = repo.get("digest", {}).get("gitCommit", "") if repo else ""
    if not re.fullmatch(r"[0-9a-f]{40}", git_commit):
        git_commit = build_definition.get("internalParameters", {}).get("sha", "")
    if not re.fullmatch(r"[0-9a-f]{40}", git_commit):
        fail("Provenanz-Quellcommit ungueltig")
    builder = predicate.get("runDetails", {}).get("builder", {}).get("id", "")
    if not builder.startswith("https://"):
        fail("Provenanz-Builder ungueltig")

    zip_data = fetch(assets[zip_name], MAX_ZIP_BYTES)
    if sha256(zip_data) != expected_zip_sha256:
        fail("Zip-Digest widerspricht SHA256SUMS")
    if sha512(zip_data) != expected_zip_sha512:
        fail("Zip-Digest widerspricht SHA512SUMS")
    if subject_digest != expected_zip_sha256:
        fail("Provenanz-Subject widerspricht SHA256SUMS")

    with tempfile.NamedTemporaryFile(suffix=".zip") as tmp:
        tmp.write(zip_data)
        tmp.flush()
        with zipfile.ZipFile(tmp.name) as archive:
            names = archive.namelist()
            binary_names = [n for n in names if n.endswith("/rustfs") or n == "rustfs"]
            if len(binary_names) != 1:
                fail(f"erwartet genau eine rustfs-Binary im Zip, gefunden: {binary_names}")
            binary = archive.read(binary_names[0])
    if len(binary) < 1024 * 1024:
        fail("Binary im Zip ungewoehnlich klein")

    manifest = build_manifest(latest, assets, sums256, sums512, {"git_commit": git_commit, "builder": builder}, binary, zip_data)
    manifest_path = args.out / f"rustfs-{latest}-ubos.1.json"
    manifest_path.write_text(json.dumps(manifest, indent=2, ensure_ascii=False) + "\n")

    body = f"""Automatischer Vorschlag des Engine-Pin-Watchers.

Upstream {pinned} -> {latest}. Der Watcher hat geladen und geprueft: Zip-Digest gegen SHA256SUMS und SHA512SUMS, SLSA-Provenanz-Subject (Commit {git_commit[:12]}), Binary-Digest. Unsignierte Summen sind das dokumentierte Restrisiko der RustFS-Releases.

Dieser Pull Request ist ein Vorschlag, kein Freigabeakt. Vor einer Pin-Hebung noetig:

- Qualifikation der Speicherpfade auf dem neuen Pin: Plattentausch am leeren Slot (automatic replacement, replacement-recovery-Abfrage, Systemobjekt-Abgleich), Pool-Erweiterung mit Rebalance, Negativfaelle (kopierte format.json, in-place Pool-Wachstum)
- Schwachstellenpruefung wiederholen
- Entscheidung zum AP36 auto-IAM-Patch des temporären Pins ubos.2 (portieren oder auf den Release-Pin zurueckfallen)
- Bestehende Labornachweise sind an den alten Pin gebunden und muessen fuer den neuen Pin wiederholt werden

Keine produktive Nutzung ohne diese Schritte. Der bisherige Pin bleibt bis zur Abnahme aktiv.
"""
    (args.out / "pr-body.md").write_text(body)
    (args.out / "state").write_text("update\n")
    (args.out / "version").write_text(f"{latest}\n")
    print(f"engine-pin-watch: {pinned} -> {latest}, Vorschlag in {manifest_path}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
