"""Bringt ein Paketverzeichnis auf den Satz einer Lockdatei.

    rocky_packages_select.py <lockdatei> <rpm-verzeichnis>

Entfernt alles, was nicht Byte fuer Byte in der Lockdatei steht, und gibt je
fehlendem Paket eine Zeile "<sha256> <dateiname>" aus.
"""
import hashlib
import json
import os
import re
import sys

NAME = re.compile(r"[A-Za-z0-9][A-Za-z0-9._+~^-]*\.rpm")
DIGEST = re.compile(r"[0-9a-f]{64}")


def wanted(lock):
    """Dateiname -> Eintrag; die Namen landen in Pfaden, also streng pruefen."""
    with open(lock, encoding="utf-8") as f:
        packages = json.load(f)["packages"]
    result = {}
    for p in packages:
        name = f"{p['name']}-{p['version']}.{p['arch']}.rpm"
        if not NAME.fullmatch(name) or not DIGEST.fullmatch(p["sha256"]) or name in result:
            raise ValueError(f"invalid package in {lock}: {name!r}")
        result[name] = p
    if not result:
        raise ValueError(f"no packages in {lock}")
    return result


def digest(path):
    with open(path, "rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


def select(lock, directory):
    want = wanted(lock)
    have = set()
    for name in os.listdir(directory):
        path = os.path.join(directory, name)
        if name in want and not os.path.islink(path) and digest(path) == want[name]["sha256"]:
            have.add(name)
        else:
            os.remove(path)
    return [(want[name]["sha256"], name) for name in sorted(set(want) - have)]


if __name__ == "__main__":
    if len(sys.argv) != 3:
        sys.exit("usage: rocky_packages_select.py <lock> <directory>")
    for sha, filename in select(sys.argv[1], sys.argv[2]):
        print(sha, filename)
