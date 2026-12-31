import gzip
import hashlib
import http.server
import os
import shutil
import subprocess
import tempfile
import threading
import unittest

import rocky_bundle_fetch as rbf
from rocky_omit import Omit

REPOMD = """<?xml version="1.0"?>
<repomd xmlns="http://linux.duke.edu/metadata/repo"><data type="primary">
<checksum type="sha256">{digest}</checksum><location href="repodata/primary.xml.gz"/></data></repomd>"""
PRIMARY = """<?xml version="1.0"?>
<metadata xmlns="http://linux.duke.edu/metadata/common"><package type="rpm">
<name>demo</name><arch>noarch</arch><version epoch="0" ver="1.0" rel="1.el10"/>
<checksum type="sha256" pkgid="YES">{digest}</checksum><size package="{size}"/>
<location href="Packages/d/demo-1.0-1.el10.noarch.rpm"/></package></metadata>"""


def sha(b):
    return hashlib.sha256(b).hexdigest()


class Handler(http.server.SimpleHTTPRequestHandler):
    def log_message(self, *a):
        pass


def pkg(name, requires=(), provides=(), version="1-1"):
    return {"name": name, "arch": "x86_64", "version": version, "sha256": "0" * 64, "bytes": 1,
            "href": f"Packages/{name}.rpm", "provides": set(provides), "requires": list(requires)}


class ClosureTest(unittest.TestCase):
    def test_follows_requires_provides_and_files(self):
        pkgs = [pkg("a", ["libb.so()(64bit)", "/bin/sh", "rpmlib(X)"]),
                pkg("b", provides=["libb.so()(64bit)"]), pkg("bash", provides=["/bin/sh"]), pkg("unused")]
        self.assertEqual(list(rbf.resolve_closure(pkgs, {"a"})), ["a", "b", "bash"])

    def test_unresolved_is_error(self):
        with self.assertRaises(rbf.FetchError):
            rbf.resolve_closure([pkg("a", ["nothing"])], {"a"})

    def test_missing_root(self):
        with self.assertRaises(rbf.FetchError):
            rbf.resolve_closure([pkg("a")], {"x"})

    def test_conditional_needs_trigger(self):
        pkgs = [pkg("a", ["(extra if other)", "(core or full)"]), pkg("extra"), pkg("core"), pkg("full"), pkg("other")]
        self.assertEqual(list(rbf.resolve_closure(pkgs, {"a"})), ["a", "core"])

    def test_conditional_added_when_trigger_present(self):
        pkgs = [pkg("a", ["(extra if other)", "other"]), pkg("extra", ["more"]), pkg("more"), pkg("other")]
        self.assertEqual(list(rbf.resolve_closure(pkgs, {"a"})), ["a", "extra", "more", "other"])

    def test_conditional_trigger_arrives_later(self):
        pkgs = [pkg("a", ["(extra if late)", "b"]), pkg("b", ["late"]), pkg("late"), pkg("extra")]
        self.assertEqual(list(rbf.resolve_closure(pkgs, {"a"})), ["a", "b", "extra", "late"])

    def test_conditional_with_arch_capability_and_parenthesised_version(self):
        pkgs = [pkg("a", ["(lib(x86-64) = 1 if other)", "((m = 1) if other)", "other"]),
                pkg("lib", provides=["lib(x86-64)"]), pkg("m"), pkg("other")]
        self.assertEqual(list(rbf.resolve_closure(pkgs, {"a"})), ["a", "lib", "m", "other"])

    def test_same_name_wins_with_version_constraint(self):
        pkgs = [pkg("a", ["(m >= 1 if o)", "o"]), pkg("m", provides=["m"]), pkg("a-alt", provides=["m"]), pkg("o")]
        self.assertEqual(list(rbf.resolve_closure(pkgs, {"a"})), ["a", "m", "o"])

    def test_unless_and_else_rejected(self):
        for dep in ("(x unless y)", "(x if y else z)"):
            with self.assertRaises(rbf.FetchError):
                rbf.resolve_closure([pkg("a", [dep])], {"a"})

    def test_alternative_already_chosen(self):
        pkgs = [pkg("a", ["(core or full)", "full"]), pkg("core"), pkg("full")]
        self.assertEqual(list(rbf.resolve_closure(pkgs, {"a"})), ["a", "full"])

    def test_and_rich_dependency_rejected(self):
        with self.assertRaises(rbf.FetchError):
            rbf.resolve_closure([pkg("a", ["(x and y)"]), pkg("x"), pkg("y")], {"a"})

    def test_newest_version_and_cycle(self):
        pkgs = [pkg("a", ["b"], version="1-1"), pkg("a", ["b"], version="1-2"), pkg("b", ["a"])]
        got = rbf.resolve_closure(pkgs, {"a"})
        self.assertEqual(got["a"]["version"], "1-2")
        self.assertEqual(list(got), ["a", "b"])


class OmitTest(unittest.TestCase):
    PKGS = [pkg("a", ["/usr/bin/py", "lib"]), pkg("py", ["pylibs"], ["/usr/bin/py"]), pkg("pylibs"), pkg("lib")]
    PY = Omit("py", "/usr/bin/py", "a", "Grund")

    def test_leaves_out_the_package_and_what_only_it_needs(self):
        self.assertEqual(list(rbf.resolve_closure(self.PKGS, {"a"}, [self.PY])), ["a", "lib"])

    def test_another_package_needing_it_is_an_error(self):
        for needs in ("py", "/usr/bin/py"):
            with self.assertRaisesRegex(rbf.FetchError, "still required"):
                rbf.resolve_closure(self.PKGS + [pkg("b", [needs])], {"a", "b"}, [self.PY])

    def test_outdated_line_is_an_error(self):
        for omit in (self.PY._replace(needed_by="lib"), self.PY._replace(package="lib"), self.PY._replace(package="none")):
            with self.assertRaises(rbf.FetchError):
                rbf.resolve_closure(self.PKGS, {"a"}, [omit])

    def test_condition_on_the_omitted_package_does_not_apply(self):
        pkgs = self.PKGS + [pkg("c", ["(extra if py)"]), pkg("extra")]
        self.assertEqual(list(rbf.resolve_closure(pkgs, {"a", "c"}, [self.PY])), ["a", "c", "lib"])


class FetchTest(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, self.tmp, True)
        self.gpg = os.path.join(self.tmp, "g")
        os.mkdir(self.gpg, 0o700)
        self.keyfile = os.path.join(self.tmp, "key.asc")
        self.rpm = b"synthetic-rpm"
        self.repo = os.path.join(self.tmp, "repo")
        os.makedirs(os.path.join(self.repo, "repodata"))
        os.makedirs(os.path.join(self.repo, "Packages", "d"))
        with open(os.path.join(self.repo, "Packages/d/demo-1.0-1.el10.noarch.rpm"), "wb") as f:
            f.write(self.rpm)
        primary = gzip.compress(PRIMARY.format(digest=sha(self.rpm), size=len(self.rpm)).encode())
        with open(os.path.join(self.repo, "repodata/primary.xml.gz"), "wb") as f:
            f.write(primary)
        self.primary_digest = sha(primary)
        self.write_repomd(self.primary_digest)
        self.sign(self.gpg, self.keyfile)
        handler = lambda *a, **k: Handler(*a, directory=self.repo, **k)
        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), handler)
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.addCleanup(self.server.shutdown)
        self.url = f"http://127.0.0.1:{self.server.server_port}"

    def write_repomd(self, digest):
        with open(os.path.join(self.repo, "repodata/repomd.xml"), "w") as f:
            f.write(REPOMD.format(digest=digest))

    def sign(self, home, keyfile):
        base = ["gpg", "--batch", "--homedir", home]
        subprocess.run(base + ["--passphrase", "", "--quick-gen-key", "t <t@example.invalid>", "rsa2048", "sign", "never"],
                       check=True, capture_output=True)
        with open(keyfile, "wb") as f:
            f.write(subprocess.run(base + ["--export"], check=True, capture_output=True).stdout)
        self.resign(home)

    def resign(self, home):
        asc = os.path.join(self.repo, "repodata/repomd.xml.asc")
        if os.path.exists(asc):
            os.remove(asc)
        subprocess.run(["gpg", "--batch", "--homedir", home, "--armor", "--detach-sign", "-o", asc,
                        os.path.join(self.repo, "repodata/repomd.xml")], check=True, capture_output=True)

    def run_fetch(self, key_sha=None):
        out = os.path.join(self.tmp, "out")
        shutil.rmtree(out, ignore_errors=True)
        return rbf.fetch(self.url, self.keyfile, key_sha or sha(open(self.keyfile, "rb").read()), ["demo"], out), out

    def test_happy_path(self):
        entries, out = self.run_fetch()
        self.assertEqual(entries[0]["version"], "1.0-1.el10")
        self.assertEqual(entries[0]["sha256"], sha(self.rpm))
        self.assertTrue(os.path.exists(os.path.join(out, "demo-1.0-1.el10.noarch.rpm")))

    def test_wrong_key_pin(self):
        with self.assertRaises(rbf.FetchError):
            self.run_fetch("a" * 64)

    def test_tampered_repomd(self):
        self.write_repomd("b" * 64)
        with self.assertRaises(rbf.FetchError):
            self.run_fetch()

    def test_signed_by_other_key(self):
        other = os.path.join(self.tmp, "g2")
        os.mkdir(other, 0o700)
        self.sign(other, os.path.join(self.tmp, "other.asc"))
        with self.assertRaises(rbf.FetchError):
            self.run_fetch()

    def test_rpm_tampered(self):
        with open(os.path.join(self.repo, "Packages/d/demo-1.0-1.el10.noarch.rpm"), "wb") as f:
            f.write(b"evil-rpm-xxx")
        with self.assertRaises(rbf.FetchError):
            self.run_fetch()
        self.assertFalse(os.path.exists(os.path.join(self.tmp, "out")))

    def test_nonempty_output_untouched(self):
        out = os.path.join(self.tmp, "keep")
        os.mkdir(out)
        with open(os.path.join(out, "keep.txt"), "w") as f:
            f.write("x")
        with self.assertRaises(rbf.FetchError):
            rbf.fetch(self.url, self.keyfile, sha(open(self.keyfile, "rb").read()), ["demo"], out)
        self.assertEqual(os.listdir(out), ["keep.txt"])

    def test_failure_removes_own_output(self):
        out = os.path.join(self.tmp, "fresh")
        with self.assertRaises(rbf.FetchError):
            rbf.fetch(self.url, self.keyfile, "a" * 64, ["demo"], out)
        self.assertFalse(os.path.exists(out))

    def test_missing_package(self):
        with self.assertRaises(rbf.FetchError):
            rbf.fetch(self.url, self.keyfile, sha(open(self.keyfile, "rb").read()), ["nope"], os.path.join(self.tmp, "o2"))


if __name__ == "__main__":
    unittest.main()
