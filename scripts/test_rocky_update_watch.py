import gzip
import http.server
import json
import os
import shutil
import subprocess
import tempfile
import threading
import unittest

import rocky_bundle_fetch as rbf
import rocky_packages_select as select
import rocky_update_watch as watch
from test_rocky_bundle_fetch import sha

REPOMD = """<?xml version="1.0"?>
<repomd xmlns="http://linux.duke.edu/metadata/repo"><revision>{revision}</revision>{parts}</repomd>"""
PART = """<data type="{kind}"><checksum type="sha256">{digest}</checksum><location href="repodata/{kind}.xml.gz"/></data>"""
PACKAGE = """<package type="rpm"><name>{name}</name><arch>x86_64</arch><version epoch="0" ver="{ver}" rel="{rel}"/>
<checksum type="sha256" pkgid="YES">{digest}</checksum><size package="{size}"/><location href="Packages/{name}-{ver}-{rel}.rpm"/>
<format><rpm:requires>{requires}</rpm:requires></format></package>"""
UPDATE = """<update type="{type}"><id>{id}</id><severity>{severity}</severity><references>{cves}</references>
<pkglist><collection><package name="{name}" version="{ver}" release="{rel}" arch="x86_64"/></collection></pkglist></update>"""


class Handler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *args):
        pass


def rpm(name, version):
    return f"synthetic {name} {version}".encode()


class VersionTest(unittest.TestCase):
    def test_order_of_rpm(self):
        # Reihenfolge mit rpm.vercmp abgeglichen. Das zweite Paar ist echt: Der
        # fruehere Vergleich hielt die GRUB-Korrektur fuer aelter.
        for old, new in (("1.0-9", "1.0-10"), ("2.12-56.el10_3.rocky.0.1", "2.12-56.el10_3.1.rocky.0.1"),
                         ("1.0~rc1-1", "1.0-1"), ("1.0-1", "1.0^git1-1"), ("1.0^git1-1", "1.0.1-1"), ("1.a-1", "1.1-1"),
                         ("2.39-147.el10", "2.39-147.el10_3.3"), ("1.0-1", "1.0a-1")):
            self.assertLess(rbf.version_cmp(old, new), 0, (old, new))
            self.assertGreater(rbf.version_cmp(new, old), 0, (old, new))
        self.assertEqual(rbf.version_cmp("0.8-05", "0.8-5"), 0)

    def test_epoch_comes_first(self):
        self.assertTrue(rbf.newer({"epoch": 1, "version": "1-1"}, {"epoch": 0, "version": "2-1"}))


class WatchTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.home = tempfile.mkdtemp()
        cls.addClassCleanup(shutil.rmtree, cls.home, True)
        cls.gpg = ["gpg", "--batch", "--homedir", cls.home]
        subprocess.run(cls.gpg + ["--passphrase", "", "--quick-gen-key", "t <t@example.invalid>", "rsa2048", "sign", "never"],
                       check=True, capture_output=True)
        cls.key = subprocess.run(cls.gpg + ["--export"], check=True, capture_output=True).stdout

    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.site = os.path.join(self.tmp, "site")
        self.put("key", self.key)
        server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), lambda *a, **k: Handler(*a, directory=self.site, **k))
        threading.Thread(target=server.serve_forever, daemon=True).start()
        self.addCleanup(server.server_close)
        self.addCleanup(server.shutdown)
        url = f"http://127.0.0.1:{server.server_port}"
        self.appliance = os.path.join(self.tmp, "appliance")
        os.mkdir(self.appliance)
        self.config = {"release": "10.3", "baseurl": url + "/{release}/os", "key_url": url + "/key", "key_sha256": sha(self.key)}
        self.set("rocky.json", json.dumps(self.config))
        self.set("packages.txt", "# Wurzeln\nkernel\n")
        self.set("packages-omit.txt", "py py kernel # Grund\n")
        self.out = os.path.join(self.tmp, "out")
        self.lock({"kernel": "6.12-1", "lib": "1-1"})
        self.repo("10.3", {"kernel": "6.12-1", "lib": "1-1"})

    def set(self, name, text):
        with open(os.path.join(self.appliance, name), "w") as f:
            f.write(text)

    def put(self, name, content):
        path = os.path.join(self.site, name)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "wb") as f:
            f.write(content)
        return path

    def lock(self, packages):
        self.set("bundle-lock-rocky.json", json.dumps({"packages": [
            {"name": n, "version": v, "arch": "x86_64", "sha256": sha(rpm(n, v)), "bytes": len(rpm(n, v))} for n, v in packages.items()]}))

    def repo(self, release, packages, updates=(), revision=None, damage=()):
        entries = []
        for name, version in {**packages, "py": "3-1"}.items():
            ver, rel = version.split("-")
            content = rpm(name, version)
            self.put(f"{release}/os/Packages/{name}-{version}.rpm", content + (b"!" if name in damage else b""))
            requires = "".join(f'<rpm:entry name="{r}"/>' for r in (("lib", "py") if name == "kernel" else ()))
            entries.append(PACKAGE.format(name=name, ver=ver, rel=rel, digest=sha(content), size=len(content), requires=requires))
        primary = '<metadata xmlns="http://linux.duke.edu/metadata/common" xmlns:rpm="http://linux.duke.edu/metadata/rpm">' + "".join(entries) + "</metadata>"
        info = "<updates>" + "".join(UPDATE.format(**{**u, "ver": u["version"].split("-")[0], "rel": u["version"].split("-")[1],
                                                      "cves": "".join(f'<reference type="cve" id="{c}"/>' for c in u["cves"])}) for u in updates) + "</updates>"
        parts = ""
        for kind, text in (("primary", primary), ("updateinfo", info)):
            data = gzip.compress(text.encode())
            self.put(f"{release}/os/repodata/{kind}.xml.gz", data + (b"!" if kind in damage else b""))
            parts += PART.format(kind=kind, digest=sha(data))
        repomd = self.put(f"{release}/os/repodata/repomd.xml", REPOMD.format(revision=revision or release, parts=parts).encode())
        if os.path.exists(repomd + ".asc"):
            os.remove(repomd + ".asc")
        subprocess.run(self.gpg + ["--armor", "--detach-sign", "-o", repomd + ".asc", repomd], check=True, capture_output=True)
        if "repomd" in damage:
            with open(repomd, "ab") as f:
                f.write(b"\n")

    def update(self, name, version, severity, ident="RLSA-2026:1", cves=("CVE-2026-1001",), type="security"):
        return {"name": name, "version": version, "severity": severity, "id": ident, "cves": cves, "type": type}

    def run_watch(self, download=False):
        shutil.rmtree(self.out, ignore_errors=True)
        return watch.watch(self.appliance, self.out, download)

    def read(self, name):
        with open(os.path.join(self.out, name)) as f:
            return f.read()

    def fails(self, pattern, download=False):
        with self.assertRaisesRegex((watch.WatchError, rbf.FetchError), pattern):
            self.run_watch(download)
        self.assertFalse(os.path.exists(os.path.join(self.out, "state")))

    def test_current(self):
        self.assertIsNone(self.run_watch())
        self.assertEqual(self.read("state"), "current\n")
        self.assertFalse(os.path.exists(os.path.join(self.out, "lock.json")))

    def test_update_with_advisories_between_the_two_versions(self):
        self.repo("10.3", {"kernel": "6.12-3", "lib": "1-1"}, [
            self.update("kernel", "6.12-1", "Critical", "RLSA-2026:1"),
            self.update("kernel", "6.12-2", "Moderate", "RLSA-2026:2", ("CVE-2026-1002", "CVE-2026-1003")),
            self.update("kernel", "6.12-3", "Important", "RLSA-2026:3"),
            self.update("kernel", "6.12-3", "Critical", "RLBA-2026:4", (), "bugfix"),
            self.update("other", "1-9", "Critical", "RLSA-2026:5")])
        self.run_watch(download=True)
        self.assertEqual(self.read("state"), "update\n")
        self.assertEqual(self.read("title"), "Rocky-Pakete: 1 Änderung, Sicherheit wichtig\n")
        text = self.read("body.md")
        for part in ("| kernel | 6.12-1 | 6.12-3 |", "RLSA-2026:2", "2 CVE", "RLSA-2026:3", "RLBA-2026:4", "CVE-2026-1003"):
            self.assertIn(part, text)
        for part in ("RLSA-2026:1]", "RLSA-2026:5", "py"):
            self.assertNotIn(part, text)
        # Der neue Satz ist mit denselben Werkzeugen verwendbar wie der eingecheckte.
        self.assertEqual(select.select(os.path.join(self.out, "lock.json"), os.path.join(self.out, "rpms")), [])
        self.assertEqual(len(os.listdir(os.path.join(self.out, "rpms"))), 2)

    def test_critical_is_in_front(self):
        self.repo("10.3", {"kernel": "6.12-2", "lib": "1-1"}, [self.update("kernel", "6.12-2", "Critical")])
        self.run_watch()
        self.assertTrue(self.read("title").startswith("KRITISCH: "))

    def test_no_security_advisory(self):
        self.repo("10.3", {"kernel": "6.12-2", "lib": "1-1"})
        self.run_watch()
        self.assertEqual(self.read("title"), "Rocky-Pakete: 1 Änderung\n")

    def test_rebuilt_package_with_the_same_version(self):
        self.lock({"kernel": "6.12-1", "lib": "1-1"})
        lock = json.loads(open(os.path.join(self.appliance, "bundle-lock-rocky.json")).read())
        lock["packages"][1]["sha256"] = "0" * 64
        self.set("bundle-lock-rocky.json", json.dumps(lock))
        self.assertEqual([c.name for c in self.run_watch()], ["lib"])

    def test_new_minor_release(self):
        for gone in (False, True):  # die alte Unterversion verschwindet spaeter vom Server
            if gone:
                shutil.rmtree(os.path.join(self.site, "10.3"))
            self.repo("10.4", {"kernel": "6.12-9", "lib": "1-0"})
            self.run_watch()
            self.assertEqual(self.read("title"), "Wechsel auf Rocky 10.4: 2 geänderte Pakete\n")
            self.assertEqual(json.loads(self.read("rocky.json"))["release"], "10.4")
            self.assertIn("container-build.sh", self.read("body.md"))
            self.assertIn("älter als bisher:** lib", self.read("body.md"))

    def test_minor_release_is_taken_from_signed_data(self):
        self.repo("10.4", {"kernel": "6.12-9", "lib": "1-1"}, revision="10.3")
        self.fails("signed metadata is for")

    def test_older_packages_are_refused(self):
        self.lock({"kernel": "6.12-2", "lib": "1-1"})
        self.fails("older packages")

    def test_nothing_published(self):
        shutil.rmtree(os.path.join(self.site, "10.3"))
        self.fails("no package data")

    def test_damaged_metadata_and_packages(self):
        new = {"kernel": "6.12-2", "lib": "1-1"}
        for damage, pattern in (("repomd", "signature"), ("primary", "digest"), ("updateinfo", "digest"), ("kernel", "signed metadata")):
            self.repo("10.3", new, damage=(damage,))
            self.fails(pattern, download=True)

    def test_other_key(self):
        self.put("key", b"other")
        self.fails("pin")

    def test_foreign_text_stays_out_of_the_pull_request(self):
        self.repo("10.3", {"kernel": "6.12-2", "lib": "1-1"}, [
            self.update("kernel", "6.12-2", "Critical](x)", cves=("CVE-2026-1001", "@someone")), self.update("kernel", "6.12-2", "Low", "@all")])
        self.run_watch()
        self.assertNotIn("@", self.read("body.md"))
        self.assertNotIn("](x)", self.read("body.md"))


if __name__ == "__main__":
    unittest.main()
