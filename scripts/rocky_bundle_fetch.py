"""Holt Rocky-Pakete aus einem Repository mit geprueftem Signaturpfad.

Kette: gepinnter OpenPGP-Schluessel (SHA-256) -> repomd.xml.asc (gpg) ->
primary.xml.gz (SHA-256 aus repomd) -> Pakete (SHA-256 aus primary).
Schreibt <name>-<version>.<arch>.rpm in das Ausgabeverzeichnis und gibt die
Bundle-Eintraege als JSON aus. Die RPM-Paketsignatur selbst prueft danach
`urbackupos-check appliance-bundle-signatures`.
"""
import argparse
import functools
import gzip
import hashlib
import json
import os
import re
import subprocess
import sys
import tempfile
import urllib.request
import xml.etree.ElementTree as ET

from rocky_omit import OmitError, parse_omit

NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9._+-]{0,127}")
MAX_META = 256 << 20
MAX_RPM = 2 << 30


class FetchError(Exception):
    pass


def sha256_file(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def download(url, dest, limit):
    if not url.startswith(("https://", "http://127.0.0.1:", "http://localhost:")):
        raise FetchError("only https (or loopback http for tests) is allowed")
    request = urllib.request.Request(url, headers={"User-Agent": "urbackupos-bundle-fetch"})
    size = 0
    with urllib.request.urlopen(request, timeout=60) as response, open(dest, "wb") as out:
        while True:
            chunk = response.read(1 << 20)
            if not chunk:
                break
            size += len(chunk)
            if size > limit:
                raise FetchError("download exceeds size limit")
            out.write(chunk)


def verify_repomd(workdir, key_file, key_sha256, repomd, signature):
    if sha256_file(key_file) != key_sha256:
        raise FetchError("key file digest does not match the pin")
    home = os.path.join(workdir, "gnupg")
    os.mkdir(home, 0o700)
    base = ["gpg", "--batch", "--no-tty", "--homedir", home]
    subprocess.run(base + ["--import", key_file], check=True, capture_output=True)
    status = subprocess.run(base + ["--status-fd", "1", "--verify", signature, repomd],
                            capture_output=True, text=True)
    if status.returncode != 0 or "[GNUPG:] GOODSIG" not in status.stdout or "[GNUPG:] VALIDSIG" not in status.stdout:
        raise FetchError("repomd.xml signature is not valid for the pinned key")


def parse_repomd(path, kind="primary"):
    ns = {"r": "http://linux.duke.edu/metadata/repo"}
    for data in ET.parse(path).getroot().findall("r:data", ns):
        if data.get("type") == kind:
            loc = data.find("r:location", ns).get("href")
            digest = data.find("r:checksum", ns)
            if digest.get("type") != "sha256":
                raise FetchError(f"{kind} checksum type must be sha256")
            return loc, digest.text.strip()
    raise FetchError(f"repomd.xml has no {kind} metadata")


def repomd_revision(path):
    """Bei Rocky die Unterversion, zum Beispiel 10.3; sie ist mit unterschrieben."""
    return (ET.parse(path).getroot().findtext("{http://linux.duke.edu/metadata/repo}revision") or "").strip()


def parse_primary(path, wanted):
    ns = {"c": "http://linux.duke.edu/metadata/common"}
    found = {}
    with gzip.open(path, "rb") as f:
        for pkg in ET.parse(f).getroot().findall("c:package", ns):
            name = pkg.find("c:name", ns).text
            if name not in wanted:
                continue
            arch = pkg.find("c:arch", ns).text
            if arch not in ("x86_64", "noarch"):
                continue
            ver = pkg.find("c:version", ns)
            version = f"{ver.get('ver')}-{ver.get('rel')}"
            digest = pkg.find("c:checksum", ns)
            if digest.get("type") != "sha256":
                raise FetchError("package checksum type must be sha256")
            entry = {"name": name, "version": version, "arch": arch, "epoch": int(ver.get("epoch") or 0),
                     "sha256": digest.text.strip(),
                     "bytes": int(pkg.find("c:size", ns).get("package")),
                     "href": pkg.find("c:location", ns).get("href")}
            old = found.get(name)
            if old is None or newer(entry, old):
                found[name] = entry
    missing = set(wanted) - set(found)
    if missing:
        raise FetchError("packages not found: " + ", ".join(sorted(missing)))
    return found


SIMPLE = r"(?:[^()\s]|\([^()\s]*\))+(?: (?:<|>|=|<=|>=) [^()\s]+)?"
CONDITIONAL = re.compile(r"\((?:[^()]|\([^()]*\))+ (?:if|unless) (?:[^()]|\([^()]*\))+\)")
IF_DEP = re.compile(r"\(((?:" + SIMPLE + r")|\((?:" + SIMPLE + r")\)) if (" + SIMPLE + r")\)")
OR_DEP = re.compile(r"\([^()]+(?: or [^()]+)+\)")
RPM_NS = "{http://linux.duke.edu/metadata/rpm}"
COMMON_NS = "{http://linux.duke.edu/metadata/common}"


def parse_primary_graph(path):
    """Liest alle x86_64/noarch-Pakete mit Provides, Requires und Dateien."""
    packages = []
    with gzip.open(path, "rb") as f:
        for pkg in ET.parse(f).getroot().findall(COMMON_NS + "package"):
            arch = pkg.find(COMMON_NS + "arch").text
            if arch not in ("x86_64", "noarch"):
                continue
            ver = pkg.find(COMMON_NS + "version")
            digest = pkg.find(COMMON_NS + "checksum")
            if digest.get("type") != "sha256":
                raise FetchError("package checksum type must be sha256")
            fmt = pkg.find(COMMON_NS + "format")

            def entries(tag):
                node = fmt.find(RPM_NS + tag) if fmt is not None else None
                return [e.get("name") for e in node] if node is not None else []

            files = [e.text for e in fmt.findall(COMMON_NS + "file")] if fmt is not None else []
            packages.append({
                "name": pkg.find(COMMON_NS + "name").text, "arch": arch, "epoch": int(ver.get("epoch") or 0),
                "version": f"{ver.get('ver')}-{ver.get('rel')}",
                "sha256": digest.text.strip(),
                "bytes": int(pkg.find(COMMON_NS + "size").get("package")),
                "href": pkg.find(COMMON_NS + "location").get("href"),
                "provides": set(entries("provides")) | set(files),
                "requires": entries("requires"),
            })
    return packages


def resolve_closure(packages, roots, omit=()):
    """Huellt die Abhaengigkeiten der Wurzelpakete deterministisch auf.

    Nicht aufloesbare Anforderungen und Rich-Dependencies sind Fehler
    (fail-closed); rpmlib()-Eintraege sind Rpm-Eigenschaften und entfallen.
    Bei mehreren Anbietern gewinnt der gleichnamige, sonst der nach Name erste.
    omit nennt einzelne Anforderungen, die offen bleiben duerfen. Eine Zeile, die
    nicht mehr passt oder nichts mehr bewirkt, ist ebenfalls ein Fehler.
    """
    latest = {}
    for pkg in packages:
        old = latest.get(pkg["name"])
        if old is None or newer(pkg, old):
            latest[pkg["name"]] = pkg
    providers = {}
    for pkg in latest.values():
        for cap in pkg["provides"] | {pkg["name"]}:
            providers.setdefault(cap, []).append(pkg["name"])
    missing = set(roots) - set(latest)
    if missing:
        raise FetchError("packages not found: " + ", ".join(sorted(missing)))
    waived = {(o.needed_by, o.capability): o for o in omit}
    for o in omit:
        if o.package not in latest or o.capability not in latest[o.package]["provides"] | {o.package}:
            raise FetchError(f"omitted package {o.package} does not provide {o.capability}")
    used = set()
    chosen, queue = set(roots), sorted(roots)

    def add(pkg_name):
        if pkg_name not in chosen:
            chosen.add(pkg_name)
            queue.append(pkg_name)

    def has(cap):
        return any(o in chosen for o in providers.get(cap.split(" ")[0], []))

    def need(cap, by):
        base = cap.split(" ")[0]
        options = sorted(providers.get(base, []))
        if not options:
            raise FetchError(f"unresolved requirement {cap} (needed by {by})")
        if not any(o in chosen for o in options):
            add(base if base in options else options[0])

    def settle(name):
        # Einfache Anforderungen zuerst, damit Alternativen schon Gewaehltes nutzen.
        for cap in sorted(latest[name]["requires"], key=lambda c: (c.startswith("("), c)):
            if cap.startswith("rpmlib("):
                continue
            if (name, cap) in waived:
                used.add((name, cap))
                continue
            cond = CONDITIONAL.fullmatch(cap)
            if cond:
                continue  # in der Fixpunktschleife unten behandelt
            alt = OR_DEP.fullmatch(cap)
            if alt:
                names = [x.strip().split(" ")[0] for x in cap[1:-1].split(" or ")]
                if any(has(n) for n in names):
                    continue
                avail = [n for n in names if providers.get(n)]
                if not avail:
                    raise FetchError(f"unresolved requirement {cap} (needed by {name})")
                need(avail[0], name)
                continue
            if cap.startswith("("):
                raise FetchError(f"rich dependency not supported: {cap} (needed by {name})")
            need(cap, name)

    # Fixpunkt: "(A if B)" verlangt A, sobald ein Anbieter von B im Satz ist.
    while True:
        while queue:
            settle(queue.pop(0))
        before = len(chosen)
        for name in sorted(chosen):
            for cap in sorted(latest[name]["requires"]):
                cond = CONDITIONAL.fullmatch(cap)
                if not cond:
                    continue
                m = IF_DEP.fullmatch(cap)
                if not m:
                    raise FetchError(f"conditional dependency not supported: {cap} (needed by {name})")
                if has(m.group(2)):
                    need(m.group(1).strip("()") if m.group(1).startswith("(") else m.group(1), name)
        if len(chosen) == before and not queue:
            break
    for key, o in waived.items():
        if o.package in chosen:
            raise FetchError(f"omitted package {o.package} is still required by another package")
        if key not in used:
            raise FetchError(f"{o.needed_by} no longer requires {o.capability}; remove the line for {o.package}")
    return {n: latest[n] for n in sorted(chosen)}


def _segments_cmp(a, b):
    """Vergleicht Version oder Release wie rpmvercmp, einschliesslich ~ und ^."""
    pattern = re.compile(r"~|\^|[0-9]+|[A-Za-z]+")
    left, right = pattern.findall(a), pattern.findall(b)
    for x, y in zip(left + [""] * len(right), right + [""] * len(left)):
        if x == y:
            if not x:
                break
            continue
        for mark, sign in (("~", -1), ("^", None)):
            if mark in (x, y):
                if sign is None:  # ^ ist neuer als das Ende, aber aelter als jeder weitere Teil
                    sign = 1 if "" in (x, y) else -1
                return sign if x == mark else -sign
        if not x or not y:
            return 1 if x else -1
        if x.isdigit() != y.isdigit():
            return 1 if x.isdigit() else -1
        if x.isdigit():
            if int(x) != int(y):
                return 1 if int(x) > int(y) else -1
            continue
        return 1 if x > y else -1
    return 0


def version_cmp(a, b):
    """Vergleicht "<version>-<release>"; positiv, wenn a neuer ist."""
    (av, _, ar), (bv, _, br) = a.rpartition("-"), b.rpartition("-")
    return _segments_cmp(av, bv) or _segments_cmp(ar, br)


version_key = functools.cmp_to_key(version_cmp)


def newer(a, b):
    return ((a.get("epoch", 0), version_key(a["version"])) > (b.get("epoch", 0), version_key(b["version"])))


def fetch(baseurl, key_file, key_sha256, names, outdir, closure=False, omit=()):
    if omit and not closure:
        raise FetchError("omitted packages need the closure mode")
    for name in names:
        if not NAME.fullmatch(name):
            raise FetchError("invalid package name")
    baseurl = baseurl.rstrip("/")
    created_dir = not os.path.exists(outdir)
    os.makedirs(outdir, exist_ok=True)
    if os.listdir(outdir):
        raise FetchError("output directory must be empty")
    try:
        return _fetch(baseurl, key_file, key_sha256, names, outdir, closure, omit)
    except BaseException:
        # Nur entfernen, was dieser Lauf selbst angelegt hat: das Verzeichnis
        # war beim Start leer oder neu, der Inhalt stammt also von uns.
        for entry in os.listdir(outdir):
            os.remove(os.path.join(outdir, entry))
        if created_dir:
            os.rmdir(outdir)
        raise


def signed_metadata(baseurl, key_file, key_sha256, work, kinds=("primary",)):
    """Holt repomd.xml und die genannten Teile; gibt Unterversion und Pfade zurueck."""
    repomd = os.path.join(work, "repomd.xml")
    sig = repomd + ".asc"
    download(baseurl + "/repodata/repomd.xml", repomd, MAX_META)
    download(baseurl + "/repodata/repomd.xml.asc", sig, MAX_META)
    verify_repomd(work, key_file, key_sha256, repomd, sig)
    paths = {}
    for kind in kinds:
        href, digest = parse_repomd(repomd, kind)
        paths[kind] = os.path.join(work, kind + ".xml.gz")
        download(baseurl + "/" + href, paths[kind], MAX_META)
        if sha256_file(paths[kind]) != digest:
            raise FetchError(f"{kind} metadata digest does not match repomd")
    return repomd_revision(repomd), paths


def lock_entries(entries):
    return [{k: entries[name][k] for k in ("name", "version", "arch", "sha256", "bytes")} for name in sorted(entries)]


def download_packages(baseurl, entries, outdir):
    for name in sorted(entries):
        e = entries[name]
        target = os.path.join(outdir, f"{name}-{e['version']}.{e['arch']}.rpm")
        tmp = target + ".part"
        download(baseurl + "/" + e["href"], tmp, MAX_RPM)
        if os.path.getsize(tmp) != e["bytes"] or sha256_file(tmp) != e["sha256"]:
            os.remove(tmp)
            raise FetchError(f"package {name} does not match signed metadata")
        os.rename(tmp, target)


def _fetch(baseurl, key_file, key_sha256, names, outdir, closure=False, omit=()):
    with tempfile.TemporaryDirectory() as work:
        _, paths = signed_metadata(baseurl, key_file, key_sha256, work)
        if closure:
            entries = resolve_closure(parse_primary_graph(paths["primary"]), set(names), omit)
        else:
            entries = parse_primary(paths["primary"], set(names))
        download_packages(baseurl, entries, outdir)
        return lock_entries(entries)


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--baseurl", required=True)
    p.add_argument("--key-file", required=True)
    p.add_argument("--key-sha256", required=True)
    p.add_argument("--out", required=True)
    p.add_argument("--closure", action="store_true", help="Abhaengigkeiten der Pakete mitbuendeln")
    p.add_argument("--omit", help="Datei mit bewusst ausgelassenen Abhaengigkeiten (packages-omit.txt)")
    p.add_argument("packages", nargs="+")
    args = p.parse_args(argv)
    try:
        omit = parse_omit(args.omit) if args.omit else ()
        entries = fetch(args.baseurl, args.key_file, args.key_sha256, args.packages, args.out, args.closure, omit)
    except (FetchError, OmitError, subprocess.CalledProcessError, OSError, ET.ParseError) as err:
        print("error:", err, file=sys.stderr)
        return 1
    json.dump({"packages": entries}, sys.stdout, indent=2, sort_keys=True)
    print()
    return 0


if __name__ == "__main__":
    sys.exit(main())
