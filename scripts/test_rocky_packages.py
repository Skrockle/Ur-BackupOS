import hashlib
import http.server
import json
import os
import re
import subprocess
import tarfile
import tempfile
import threading
import unittest

import rocky_omit
import rocky_packages_publish as publish
import rocky_packages_select as select

ROOT = os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "deploy", "appliance")


def sha(b):
    return hashlib.sha256(b).hexdigest()


class TempTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = tmp.name

    def write(self, name, content):
        path = os.path.join(self.tmp, name)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "wb") as f:
            f.write(content if isinstance(content, bytes) else content.encode())
        return path

    def lock(self, packages, name="lock.json"):
        """packages: Name -> Inhalt; Version und Architektur sind fest."""
        return self.write(name, json.dumps({"packages": [
            {"name": n, "version": "1-1.el10", "arch": "x86_64", "sha256": sha(c), "bytes": len(c)}
            for n, c in packages.items()]}))


class OmitTest(TempTest):
    HEAD = "Unsatisfied dependencies for xfsprogs-6.16.0-2.el10_3.x86_64:\n"
    PYTHON = "\t/usr/bin/python3 is needed by (installed) xfsprogs-6.16.0-2.el10_3.x86_64\n"

    def omit(self, text="python3 /usr/bin/python3 xfsprogs # Grund\n"):
        return rocky_omit.parse_omit(self.write("omit.txt", text))

    def test_repository_file(self):
        entries = rocky_omit.parse_omit(os.path.join(ROOT, "packages-omit.txt"))
        self.assertEqual({e.package for e in entries}, {"python3", "fwupd", "os-prober"})

    def test_reason_is_required_and_lines_are_unique(self):
        line = "python3 /usr/bin/python3 xfsprogs"
        for text in (line, line + " #", "python3 # Grund", (line + " # Grund\n") * 2):
            with self.assertRaises(rocky_omit.OmitError):
                self.omit(text)

    def test_exact_match(self):
        rocky_omit.check_unmet(self.HEAD + self.PYTHON, self.omit())

    def test_version_condition(self):
        out = "Unsatisfied dependencies for shim-x64-16.1-2.el10.x86_64:\n" \
              "\tdbxtool >= 0.6-3 is needed by (installed) shim-x64-16.1-2.el10.x86_64\n"
        rocky_omit.check_unmet(out, self.omit("fwupd dbxtool shim-x64 # Grund\n"))

    def test_anything_else_fails(self):
        extra = "\tlibfoo.so.1()(64bit) is needed by (installed) bar-1-1.el10.x86_64\n"
        for out in ("", self.HEAD, self.HEAD + self.PYTHON + extra,
                    self.HEAD + self.PYTHON.replace("xfsprogs", "other"),
                    self.HEAD + self.PYTHON + "\tfoo conflicts with bar-1-1.x86_64\n",
                    "error: cannot open Packages database\n"):
            with self.assertRaises(rocky_omit.OmitError, msg=out):
                rocky_omit.check_unmet(out, self.omit())


class SelectTest(TempTest):
    def test_keeps_only_identical_files(self):
        lock = self.lock({"same": b"same", "changed": b"new", "gone": b"gone"})
        for name, content in (("same", b"same"), ("changed", b"old"), ("extra", b"extra")):
            self.write(f"rpms/{name}-1-1.el10.x86_64.rpm", content)
        got = select.select(lock, os.path.join(self.tmp, "rpms"))
        self.assertEqual(got, [(sha(b"new"), "changed-1-1.el10.x86_64.rpm"), (sha(b"gone"), "gone-1-1.el10.x86_64.rpm")])
        self.assertEqual(os.listdir(os.path.join(self.tmp, "rpms")), ["same-1-1.el10.x86_64.rpm"])

    def test_links_are_not_kept(self):
        lock = self.lock({"a": b"a"})
        os.mkdir(os.path.join(self.tmp, "rpms"))
        os.symlink(self.write("outside", b"a"), os.path.join(self.tmp, "rpms", "a-1-1.el10.x86_64.rpm"))
        self.assertEqual(len(select.select(lock, os.path.join(self.tmp, "rpms"))), 1)
        self.assertTrue(os.path.exists(os.path.join(self.tmp, "outside")))

    def test_names_cannot_leave_the_directory(self):
        for name in ("../x", "/x", "a b", ""):
            with self.assertRaises(ValueError):
                select.wanted(self.lock({name: b"a"}))
        with self.assertRaises(ValueError):
            select.wanted(self.lock({}))


CURL = """#!/bin/sh
# Stellvertreter fuer curl: liest die Adresse aus dem Ordner $SITE.
while [ $# -gt 0 ]; do case "$1" in -o) out=$2; shift;; https://site/*) url=$1;; esac; shift; done
echo "$url" >> "$SITE/log"
[ -f "$SITE/${url#https://site/}" ] || { echo "404 $url" >&2; exit 22; }
exec cat "$SITE/${url#https://site/}" > "${out:-/dev/stdout}"
"""


class FetchInputsTest(TempTest):
    def setUp(self):
        super().setUp()
        here = os.path.dirname(os.path.abspath(__file__))
        for name in ("image/fetch-inputs.sh", "rocky_packages_select.py"):
            self.write("repo/scripts/" + name, open(os.path.join(here, name), "rb").read())
        os.chmod(self.write("bin/curl", CURL), 0o755)
        for name in ("same", "extra"):
            self.write(f"in/rpms/{name}-1-1.el10.x86_64.rpm", name)
        for name in ("tools/parted.rpm", "restic", "rustfs"):
            self.write("in/" + name, name)
        self.write("site/r/releases/download/inputs-1/inputs.txt", "inputs.tar.00\n")
        with tarfile.open(os.path.join(self.tmp, "site/r/releases/download/inputs-1/inputs.tar.00"), "w") as tar:
            for name in ("rpms", "tools", "restic", "rustfs"):
                tar.add(os.path.join(self.tmp, "in", name), name)
        self.lock({"same": b"same", "new": b"new"}, "repo/deploy/appliance/bundle-lock-rocky.json")
        self.out = os.path.join(self.tmp, "out")

    def fetch(self):
        env = {**os.environ, "SITE": os.path.join(self.tmp, "site"), "PATH": os.path.join(self.tmp, "bin") + ":" + os.environ["PATH"]}
        return subprocess.run(["bash", os.path.join(self.tmp, "repo/scripts/image/fetch-inputs.sh"),
                               "https://site/r/releases/download/inputs-1", self.out], env=env, capture_output=True, text=True)

    def test_archive_plus_single_packages(self):
        self.write(f"site/r/releases/download/rocky-packages/{sha(b'new')}.rpm", b"new")
        run = self.fetch()
        self.assertEqual(run.returncode, 0, run.stderr)
        self.assertEqual(sorted(os.listdir(self.out + "/rpms")), ["new-1-1.el10.x86_64.rpm", "same-1-1.el10.x86_64.rpm"])
        self.assertTrue(os.path.exists(self.out + "/tools/parted.rpm"))

    def test_unavailable_package_stops(self):
        self.assertNotEqual(self.fetch().returncode, 0)

    def test_two_lock_files_stop_before_the_download(self):
        self.lock({"same": b"same"}, "repo/deploy/appliance/bundle-lock-other.json")
        self.assertNotEqual(self.fetch().returncode, 0)
        self.assertFalse(os.path.exists(os.path.join(self.tmp, "site/log")))


class Forge(http.server.BaseHTTPRequestHandler):
    """Der kleine Teil der Gitea-Schnittstelle, den das Hochladen braucht."""

    def log_message(self, *args):
        pass

    def answer(self, status, body):
        body = body if isinstance(body, bytes) else json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def release(self):
        return {"id": 7, "assets": [{"name": n, "size": len(c)} for n, c in self.server.files.items()]}

    def do_GET(self):
        if self.path == "/o/r/releases/download/rocky-packages/" + self.path.rsplit("/", 1)[1]:
            self.server.anonymous.append("Authorization" not in self.headers)
            self.answer(200, self.server.files[self.path.rsplit("/", 1)[1]])
        elif self.server.exists:
            self.answer(200, self.release())
        else:
            self.answer(404, {})

    def do_POST(self):
        body = self.rfile.read(int(self.headers["Content-Length"]))
        if self.path == "/api/v1/repos/o/r/releases":
            self.server.exists = json.loads(body)
            self.answer(201, self.release())
            return
        content = re.search(rb"\r\n\r\n(.*)\r\n--[0-9a-f]+--\r\n$", body, re.S).group(1)
        self.server.files[self.path.rsplit("name=", 1)[1]] = content + self.server.damage
        self.answer(201, {})


class PublishTest(TempTest):
    def setUp(self):
        super().setUp()
        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Forge)
        self.server.files, self.server.exists, self.server.damage, self.server.anonymous = {}, None, b"", []
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        self.release = publish.Release(f"http://127.0.0.1:{self.server.server_port}/api/v1", "o/r", "t")
        self.new = self.lock({"old": b"old", "new": b"new"})
        self.packages = publish.missing(self.new, self.lock({"old": b"old"}, "old.json"))
        self.write("rpms/new-1-1.el10.x86_64.rpm", b"new")

    def run_publish(self):
        publish.publish(self.release, os.path.join(self.tmp, "rpms"), self.packages, say=lambda *a: None)

    def test_creates_a_prerelease_and_uploads_only_what_is_missing(self):
        self.run_publish()
        self.assertEqual(self.server.files, {sha(b"new") + ".rpm": b"new"})
        self.assertIs(self.server.exists["prerelease"], True)
        self.assertEqual(self.server.exists["tag_name"], "rocky-packages")
        self.assertEqual(self.server.anonymous, [True])

    def test_existing_files_are_never_replaced(self):
        self.server.exists, self.server.files = {}, {sha(b"new") + ".rpm": b"was"}
        self.server.exists = {"tag_name": "rocky-packages"}
        self.run_publish()
        self.assertEqual(self.server.files, {sha(b"new") + ".rpm": b"was"})
        self.server.files = {sha(b"new") + ".rpm": b"other size"}
        with self.assertRaises(publish.PublishError):
            self.run_publish()

    def test_damaged_file_is_not_uploaded(self):
        self.write("rpms/new-1-1.el10.x86_64.rpm", b"bad")
        with self.assertRaises(publish.PublishError):
            self.run_publish()
        self.assertEqual(self.server.files, {})

    def test_damaged_upload_is_noticed(self):
        self.server.damage = b"!"
        with self.assertRaises(publish.PublishError):
            self.run_publish()

    def test_token_goes_only_to_https(self):
        for api in ("http://git.example/api/v1", "https://git.example/api/v2", "https://git.example/x?/api/v1"):
            with self.assertRaises(publish.PublishError):
                publish.Release(api, "o/r", "t")


if __name__ == "__main__":
    unittest.main()
