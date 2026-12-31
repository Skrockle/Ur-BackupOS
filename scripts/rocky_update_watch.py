"""Vergleicht den Paketsatz des Images mit dem Stand bei Rocky.

    rocky_update_watch.py --out <neues verzeichnis> [--download]

Liest deploy/appliance/{rocky.json,packages.txt,packages-omit.txt} und die
Lockdatei. Alles von Rocky geht durch dieselbe Kette wie in rocky_bundle_fetch.py:
gepinnter Schluessel, unterschriebenes repomd.xml, SHA-256 der Teile und Pakete.

Ergebnis in <out>: state ("current" oder "update"); bei "update" ausserdem
lock.json, rocky.json, report.json, title, body.md und mit --download rpms/.
Das Skript aendert nichts am Checkout und veroeffentlicht nichts.
"""
import argparse
import collections
import gzip
import json
import os
import re
import sys
import tempfile
import urllib.error
import xml.etree.ElementTree as ET

import rocky_bundle_fetch as rbf
from rocky_omit import OmitError, parse_omit

SEVERITIES = ("Critical", "Important", "Moderate", "Low")
GERMAN = {"Critical": "kritisch", "Important": "wichtig", "Moderate": "mittel", "Low": "niedrig", "": "ohne Einstufung"}
RELEASE = re.compile(r"(\d+)\.(\d+)")
ADVISORY = re.compile(r"[A-Z]{4}-\d{4}:\d+")
CVE = re.compile(r"CVE-\d{4}-\d{4,}")
Change = collections.namedtuple("Change", "name old new advisories")
Advisory = collections.namedtuple("Advisory", "id security severity cves")


class WatchError(Exception):
    pass


def load(path):
    with open(path, encoding="utf-8") as f:
        return json.load(f)


def roots(path):
    with open(path, encoding="utf-8") as f:
        return [line.strip() for line in f if line.strip() and not line.startswith("#")]


def next_release(release):
    major, minor = RELEASE.fullmatch(release).groups()
    return f"{major}.{int(minor) + 1}"


def published(baseurl):
    """Gibt es unter dieser Adresse Paketdaten? Nur 404 heisst nein, alles andere ist ein Fehler."""
    with tempfile.NamedTemporaryFile() as probe:
        try:
            rbf.download(baseurl + "/repodata/repomd.xml", probe.name, rbf.MAX_META)
        except urllib.error.HTTPError as err:
            if err.code == 404:
                return False
            raise
    return True


def newest_release(config):
    """Geht von der festgehaltenen Unterversion aus so weit vor, wie es Paketdaten gibt."""
    release = config["release"]
    found = release if published(config["baseurl"].format(release=release)) else None
    for _ in range(9):
        release = next_release(release)
        if not published(config["baseurl"].format(release=release)):
            break
        found = release
    if found is None:
        raise WatchError(f"no package data for Rocky {config['release']} or its successor")
    return found


def advisories(path):
    """Name -> Liste (Version-Release, Advisory) aus dem unterschriebenen updateinfo."""
    result = collections.defaultdict(list)
    with gzip.open(path, "rb") as f:
        for update in ET.parse(f).getroot().findall("update"):
            ident = (update.findtext("id") or "").strip()
            if not ADVISORY.fullmatch(ident):
                continue
            severity = (update.findtext("severity") or "").strip()
            cves = {r.get("id") or "" for r in update.iter("reference") if r.get("type") == "cve"}
            entry = Advisory(ident, update.get("type") == "security", severity if severity in SEVERITIES else "",
                             tuple(sorted(c for c in cves if CVE.fullmatch(c))))
            for package in update.iter("package"):
                if package.get("arch") in ("x86_64", "noarch"):
                    result[package.get("name")].append((f"{package.get('version')}-{package.get('release')}", entry))
    return result


def compare(old, new, known):
    """Aenderungen von einem Paketsatz zum anderen mit den Meldungen dazwischen."""
    changes = []
    for name in sorted(set(old) | set(new)):
        before, after = old.get(name), new.get(name)
        if before and after and before["sha256"] == after["sha256"]:
            continue
        found = {}
        if before and after:
            for version, entry in known.get(name, ()):
                if rbf.version_cmp(version, before["version"]) > 0 and rbf.version_cmp(version, after["version"]) <= 0:
                    found[entry.id] = entry
        changes.append(Change(name, before and before["version"], after and after["version"],
                              tuple(found[i] for i in sorted(found))))
    return changes


def older(changes):
    return [c for c in changes if c.old and c.new and rbf.version_cmp(c.new, c.old) < 0]


def highest(changes):
    """Hoechste Einstufung aller Sicherheitsmeldungen; None ohne Sicherheitsmeldung."""
    found = {a.severity for c in changes for a in c.advisories if a.security}
    return next((s for s in SEVERITIES + ("",) if s in found), None)


def title(changes, old_release, new_release):
    worst = highest(changes)
    text = f"Rocky-Pakete: {len(changes)} {'Änderung' if len(changes) == 1 else 'Änderungen'}"
    if old_release != new_release:
        text = f"Wechsel auf Rocky {new_release}: {len(changes)} geänderte Pakete"
    if worst == "Critical":
        return "KRITISCH: " + text
    if worst is not None:
        return text + f", Sicherheit {GERMAN[worst]}"
    return text


def body(changes, old_release, new_release, size_old, size_new):
    lines = []
    worst = highest(changes)
    if worst == "Critical":
        lines += ["**Rocky stuft mindestens eine dieser Lücken als kritisch ein.**", ""]
    if old_release != new_release:
        lines += [f"**Neue Unterversion:** Rocky {new_release} ist da, bisher {old_release}. Rocky pflegt immer nur die neueste, "
                  f"für {old_release} kommen keine Sicherheitsupdates mehr.", "",
                  "Von Hand mit ändern: der Digest des Baucontainers in `scripts/image/container-build.sh` "
                  f"(Image `rockylinux/rockylinux:{new_release}`). Er baut nur und kommt nicht ins Image.", ""]
    lines += [f"Paketsatz: {size_old / 1e6:.0f} → {size_new / 1e6:.0f} MB.", "",
              "| Paket | bisher | neu | Meldungen |", "| --- | --- | --- | --- |"]
    # Dringendes zuerst.
    rank = {s: i for i, s in enumerate(SEVERITIES + ("",))}
    def key(c):
        w = highest([c])
        return (rank[w] if w is not None else len(rank), c.name)
    cves = set()
    for c in sorted(changes, key=key):
        notes = []
        for a in c.advisories:
            link = f"[{a.id}](https://errata.rockylinux.org/{a.id})"
            notes.append(f"{link} {GERMAN[a.severity]}, {len(a.cves)} CVE" if a.security else link)
            cves.update((v, a.id) for v in a.cves)
        lines.append(f"| {c.name} | {c.old or 'neu im Satz'} | {c.new or 'entfällt'} | {'<br>'.join(notes) or '–'} |")
    if cves:
        by_id = collections.defaultdict(list)
        for v, ident in sorted(cves):
            by_id[ident].append(v)
        lines += ["", "<details><summary>CVE-Nummern je Meldung</summary>", ""]
        lines += [f"- {ident}: {', '.join(by_id[ident])}" for ident in sorted(by_id)]
        lines += ["", "</details>"]
    if older(changes):
        lines += ["", "**Achtung, älter als bisher:** " + ", ".join(c.name for c in older(changes))]
    return "\n".join(lines) + "\n"


def write(out, name, content):
    with open(os.path.join(out, name), "w", encoding="utf-8") as f:
        f.write(content if isinstance(content, str) else json.dumps(content, indent=2, sort_keys=True, ensure_ascii=False) + "\n")


def watch(appliance, out, download=False, key_file=None):
    config = load(os.path.join(appliance, "rocky.json"))
    locks = [n for n in os.listdir(appliance) if re.fullmatch(r"bundle-lock-.*\.json", n)]
    if len(locks) != 1:
        raise WatchError(f"expected one lock file, found {len(locks)}")
    old = {p["name"]: p for p in load(os.path.join(appliance, locks[0]))["packages"]}
    omit = parse_omit(os.path.join(appliance, "packages-omit.txt"))
    os.mkdir(out)
    if key_file is None:
        key_file = os.path.join(out, "key")
        rbf.download(config["key_url"], key_file, 1 << 20)
    release = newest_release(config)
    base = config["baseurl"].format(release=release)
    with tempfile.TemporaryDirectory() as work:
        revision, paths = rbf.signed_metadata(base, key_file, config["key_sha256"], work, ("primary", "updateinfo"))
        # Die Adresse ist nicht unterschrieben, die Unterversion in repomd.xml schon.
        if revision != release:
            raise WatchError(f"the signed metadata is for {revision!r}, not for {release}")
        entries = rbf.resolve_closure(rbf.parse_primary_graph(paths["primary"]), roots(os.path.join(appliance, "packages.txt")), omit)
        known = advisories(paths["updateinfo"])
    new = {p["name"]: p for p in rbf.lock_entries(entries)}
    changes = compare(old, new, known)
    if release == config["release"]:
        back = older(changes)
        if back:  # ein alter Spiegel oder jemand, der alte unterschriebene Daten einspielt
            raise WatchError("Rocky offers older packages than the lock file: " + ", ".join(c.name for c in back))
        if not changes:
            write(out, "state", "current\n")
            return None
    size = [sum(p["bytes"] for p in s.values()) for s in (old, new)]
    write(out, "lock.json", {"packages": list(new.values())})
    write(out, "rocky.json", {**config, "release": release})
    write(out, "report.json", {"old_release": config["release"], "new_release": release, "severity": highest(changes),
                               "changes": [{"name": c.name, "old": c.old, "new": c.new, "advisories": [a.id for a in c.advisories]} for c in changes]})
    write(out, "title", title(changes, config["release"], release) + "\n")
    write(out, "body.md", body(changes, config["release"], release, *size))
    if download:
        os.mkdir(os.path.join(out, "rpms"))
        rbf.download_packages(base, entries, os.path.join(out, "rpms"))
    write(out, "state", "update\n")
    return changes


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--appliance", default=os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "deploy", "appliance"))
    parser.add_argument("--out", required=True)
    parser.add_argument("--download", action="store_true")
    args = parser.parse_args(argv)
    try:
        changes = watch(args.appliance, args.out, args.download)
    except (WatchError, OmitError, rbf.FetchError, ET.ParseError, OSError, ValueError) as err:
        print("error:", err, file=sys.stderr)
        return 1
    if changes is None:
        print("Der Paketsatz ist aktuell")
    else:
        with open(os.path.join(args.out, "title"), encoding="utf-8") as f:
            print(f.read().strip())
    return 0


if __name__ == "__main__":
    sys.exit(main())
