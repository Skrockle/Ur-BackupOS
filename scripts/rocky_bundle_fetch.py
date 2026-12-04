"""Holt Rocky-Pakete aus einem Repository mit geprueftem Signaturpfad.

Kette: gepinnter OpenPGP-Schluessel (SHA-256) -> repomd.xml.asc (gpg) ->
primary.xml.gz (SHA-256 aus repomd) -> Pakete (SHA-256 aus primary).
Schreibt <name>-<version>.<arch>.rpm in das Ausgabeverzeichnis und gibt die
Bundle-Eintraege als JSON aus. Die RPM-Paketsignatur selbst prueft danach
`urbackupos-check appliance-bundle-signatures`.
"""
import argparse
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


def parse_repomd(path):
    ns = {"r": "http://linux.duke.edu/metadata/repo"}
    for data in ET.parse(path).getroot().findall("r:data", ns):
        if data.get("type") == "primary":
            loc = data.find("r:location", ns).get("href")
            digest = data.find("r:checksum", ns)
            if digest.get("type") != "sha256":
                raise FetchError("primary checksum type must be sha256")
            return loc, digest.text.strip()
    raise FetchError("repomd.xml has no primary metadata")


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
            entry = {"name": name, "version": version, "arch": arch,
                     "sha256": digest.text.strip(),
                     "bytes": int(pkg.find("c:size", ns).get("package")),
                     "href": pkg.find("c:location", ns).get("href")}
            old = found.get(name)
            if old is None or _vkey(version) > _vkey(old["version"]):
                found[name] = entry
    missing = set(wanted) - set(found)
    if missing:
        raise FetchError("packages not found: " + ", ".join(sorted(missing)))
    return found


def _vkey(version):
    return [int(p) if p.isdigit() else p for p in re.split(r"(\d+)", version) if p]


def fetch(baseurl, key_file, key_sha256, names, outdir):
    for name in names:
        if not NAME.fullmatch(name):
            raise FetchError("invalid package name")
    baseurl = baseurl.rstrip("/")
    created_dir = not os.path.exists(outdir)
    os.makedirs(outdir, exist_ok=True)
    if os.listdir(outdir):
        raise FetchError("output directory must be empty")
    try:
        return _fetch(baseurl, key_file, key_sha256, names, outdir)
    except BaseException:
        # Nur entfernen, was dieser Lauf selbst angelegt hat: das Verzeichnis
        # war beim Start leer oder neu, der Inhalt stammt also von uns.
        for entry in os.listdir(outdir):
            os.remove(os.path.join(outdir, entry))
        if created_dir:
            os.rmdir(outdir)
        raise


def _fetch(baseurl, key_file, key_sha256, names, outdir):
    with tempfile.TemporaryDirectory() as work:
        repomd = os.path.join(work, "repomd.xml")
        sig = repomd + ".asc"
        download(baseurl + "/repodata/repomd.xml", repomd, MAX_META)
        download(baseurl + "/repodata/repomd.xml.asc", sig, MAX_META)
        verify_repomd(work, key_file, key_sha256, repomd, sig)
        href, digest = parse_repomd(repomd)
        primary = os.path.join(work, "primary.xml.gz")
        download(baseurl + "/" + href, primary, MAX_META)
        if sha256_file(primary) != digest:
            raise FetchError("primary metadata digest does not match repomd")
        entries = parse_primary(primary, set(names))
        result = []
        for name in sorted(entries):
            e = entries[name]
            target = os.path.join(outdir, f"{name}-{e['version']}.{e['arch']}.rpm")
            tmp = target + ".part"
            download(baseurl + "/" + e["href"], tmp, MAX_RPM)
            if os.path.getsize(tmp) != e["bytes"] or sha256_file(tmp) != e["sha256"]:
                os.remove(tmp)
                raise FetchError(f"package {name} does not match signed metadata")
            os.rename(tmp, target)
            result.append({k: e[k] for k in ("name", "version", "arch", "sha256", "bytes")})
        return result


def main(argv=None):
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument("--baseurl", required=True)
    p.add_argument("--key-file", required=True)
    p.add_argument("--key-sha256", required=True)
    p.add_argument("--out", required=True)
    p.add_argument("packages", nargs="+")
    args = p.parse_args(argv)
    try:
        entries = fetch(args.baseurl, args.key_file, args.key_sha256, args.packages, args.out)
    except (FetchError, subprocess.CalledProcessError, OSError, ET.ParseError) as err:
        print("error:", err, file=sys.stderr)
        return 1
    json.dump({"packages": entries}, sys.stdout, indent=2, sort_keys=True)
    print()
    return 0


if __name__ == "__main__":
    sys.exit(main())
