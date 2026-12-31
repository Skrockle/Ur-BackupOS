"""Legt Rocky-Pakete einzeln im Release "rocky-packages" ab.

    UBOS_PUBLISH_TOKEN=... rocky_packages_publish.py --api <https://.../api/v1> \\
      --repo <besitzer/name> --rpms <verzeichnis> --lock <lockdatei> \\
      --covered-by <lockdatei> --key-file <schluessel> --check <urbackupos-check>

Hochgeladen wird, was in --lock steht, aber nicht in --covered-by (dem Satz, den
der Bau schon beziehen kann). Vorher prueft check-signatures.sh das ganze
Verzeichnis: Satz, Groesse, SHA-256 und die Signatur mit dem gepinnten
Rocky-Schluessel. Eine vorhandene Datei wird nie ersetzt; passt ihre Groesse
nicht, bricht der Lauf ab. Jede neue Datei wird zurueckgelesen und verglichen.
"""
import argparse
import hashlib
import json
import os
import re
import subprocess
import sys
import urllib.error
import urllib.request
import uuid

from rocky_packages_select import wanted

TAG = "rocky-packages"
AGENT = "urbackupos-rocky-packages/1.0"  # die Instanz lehnt die Kennung von urllib ab
TITLE = "Rocky-Pakete für den Imagebau"
BODY = """Einzelne Pakete für den Freigabe-Workflow, keine Version von Ur-BackupOS.

- Unveränderte, signierte Pakete aus Rocky Linux 10, Dateiname ist die SHA-256-Prüfsumme

Der Bau prüft jede Datei gegen Angaben im Quelltext."""
MAX_RPM = 95 << 20  # Grenze des vorgeschalteten Dienstes: 100 MB je Anfrage


class PublishError(Exception):
    pass


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


class Release:
    def __init__(self, api, repo, token):
        if not re.fullmatch(r"https://[^/?#]+/api/v1|http://127\.0\.0\.1:\d+/api/v1", api):
            raise PublishError("the API address must be https and end in /api/v1")
        if not re.fullmatch(r"[A-Za-z0-9._-]+/[A-Za-z0-9._-]+", repo):
            raise PublishError("invalid repository name")
        self.base = f"{api}/repos/{repo}/releases"
        self.files = f"{api[:-len('/api/v1')]}/{repo}/releases/download/{TAG}/"
        self.token = token
        self.opener = urllib.request.build_opener(NoRedirect)

    def call(self, method, url, data=None, content_type="application/json"):
        headers = {"User-Agent": AGENT, "Authorization": "token " + self.token}
        if data is not None:
            headers["Content-Type"] = content_type
        request = urllib.request.Request(url, data=data, headers=headers, method=method)
        with self.opener.open(request, timeout=600) as response:
            return json.load(response)

    def open(self):
        """Release-Nummer und vorhandene Dateien (Name -> Groesse); legt es notfalls an."""
        try:
            release = self.call("GET", f"{self.base}/tags/{TAG}")
        except urllib.error.HTTPError as err:
            if err.code != 404:
                raise
            release = self.call("POST", self.base, json.dumps({
                "tag_name": TAG, "name": TITLE, "body": BODY, "prerelease": True, "draft": False}).encode())
        return release["id"], {a["name"]: a["size"] for a in release.get("assets") or []}

    def upload(self, release, name, content):
        boundary = uuid.uuid4().hex
        body = (f"--{boundary}\r\nContent-Disposition: form-data; name=\"attachment\"; filename=\"{name}\"\r\n"
                "Content-Type: application/octet-stream\r\n\r\n").encode() + content + f"\r\n--{boundary}--\r\n".encode()
        self.call("POST", f"{self.base}/{release}/assets?name={name}", body, f"multipart/form-data; boundary={boundary}")

    def published_digest(self, name):
        # Ohne Token, so wie fetch-inputs.sh die Datei spaeter holt.
        request = urllib.request.Request(self.files + name, headers={"User-Agent": AGENT})
        with self.opener.open(request, timeout=600) as response:
            return hashlib.sha256(response.read(MAX_RPM + 1)).hexdigest()


def missing(lock, covered):
    have = {p["sha256"] for p in wanted(covered).values()}
    return {name: p for name, p in wanted(lock).items() if p["sha256"] not in have}


def publish(release, directory, packages, say=print):
    number, assets = release.open()
    for name, p in sorted(packages.items()):
        asset = p["sha256"] + ".rpm"
        if asset in assets:
            if assets[asset] != p["bytes"]:
                raise PublishError(f"{asset} exists with another size; not replaced")
            say(f"vorhanden: {name}")
            continue
        path = os.path.join(directory, name)
        with open(path, "rb") as f:
            content = f.read(MAX_RPM + 1)
        if len(content) != p["bytes"] or hashlib.sha256(content).hexdigest() != p["sha256"]:
            raise PublishError(f"{name} does not match the lock file")
        release.upload(number, asset, content)
        if release.published_digest(asset) != p["sha256"]:
            raise PublishError(f"{asset} reads back differently")
        say(f"hochgeladen: {name}")


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("api", "repo", "rpms", "lock", "covered-by", "key-file", "check"):
        parser.add_argument("--" + name, required=True)
    args = parser.parse_args(argv)
    token = os.environ.pop("UBOS_PUBLISH_TOKEN", "")
    try:
        if not token:
            raise PublishError("UBOS_PUBLISH_TOKEN is missing")
        packages = missing(args.lock, args.covered_by)
        if not packages:
            print("Nichts hochzuladen")
            return 0
        here = os.path.dirname(os.path.abspath(__file__))
        subprocess.run(["bash", os.path.join(here, "image", "check-signatures.sh"),
                        args.rpms, args.lock, args.key_file, args.check], check=True)
        publish(Release(args.api, args.repo, token), args.rpms, packages)
    except (PublishError, ValueError, OSError, subprocess.CalledProcessError) as err:
        print("error:", err, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
