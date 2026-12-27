import hashlib
import json
import os
import shutil
import stat
import subprocess
import tempfile
import unittest

import appliance_payload as ap

FAKE_GO = """#!/bin/sh
[ "$GOTOOLCHAIN" = go1.99.7 ] || exit 1
# Ersatz fuer "go build ... -o <ziel> ./cmd/<name>": schreibt den Namen als Inhalt.
while [ $# -gt 0 ]; do
  case "$1" in -o) out=$2; shift;; ./cmd/*) name=${1#./cmd/};; esac
  shift
done
printf 'binary %s\\n' "$name" > "$out"
"""


def sha(data):
    return hashlib.sha256(data).hexdigest()


class PayloadTest(unittest.TestCase):
    def setUp(self):
        self.tmp = os.path.realpath(tempfile.mkdtemp())
        self.addCleanup(shutil.rmtree, self.tmp)
        self.repo = os.path.join(self.tmp, "repo")
        backends = os.path.join(self.repo, "deploy", "backends")
        os.makedirs(backends)
        with open(os.path.join(self.repo, ".go-version"), "w") as f:
            f.write("1.99.7\n")
        self.restic = b"restic engine"
        self.rustfs = b"rustfs engine"
        with open(os.path.join(backends, "profiles.json"), "w") as f:
            json.dump({"profiles": [{"name": "restic", "profile": "restic-0.19.1-ubos.1",
                                     "binary_sha256": sha(self.restic), "binary_bytes": len(self.restic)},
                                    {"name": "rest-server", "profile": "x", "binary_sha256": "0" * 64,
                                     "binary_bytes": 1}]}, f)
        with open(os.path.join(backends, "rustfs-active.conf"), "w") as f:
            f.write("rustfs-1.0.7-ubos.2\n")
        with open(os.path.join(backends, "rustfs-1.0.7-ubos.2.json"), "w") as f:
            json.dump({"profile": "rustfs-1.0.7-ubos.2", "binary_sha256": sha(self.rustfs),
                       "binary_bytes": len(self.rustfs)}, f)
        git = ["git", "-C", self.repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid"]
        subprocess.run(["git", "init", "-q", self.repo], check=True)
        subprocess.run(git + ["add", "."], check=True)
        subprocess.run(git + ["commit", "-qm", "fixture"], check=True)
        self.go = os.path.join(self.tmp, "go")
        with open(self.go, "w") as f:
            f.write(FAKE_GO)
        os.chmod(self.go, 0o755)
        self.out = os.path.join(self.tmp, "payload")

    def engine(self, name, data):
        path = os.path.join(self.tmp, name + ".bin")
        with open(path, "wb") as f:
            f.write(data)
        return path

    def build(self, engines=None):
        return ap.build(self.repo, self.out, engines or {}, go=self.go)

    def test_build_components_only_verifies(self):
        manifest = self.build()
        self.assertEqual([e["name"] for e in manifest["files"]], sorted(ap.COMPONENTS))
        self.assertEqual(ap.verify(self.out), manifest)
        self.assertEqual(len(manifest["source_commit"]), 40)

    def test_build_with_pinned_engines(self):
        manifest = self.build({"restic": self.engine("r", self.restic), "rustfs": self.engine("f", self.rustfs)})
        engines = [e for e in manifest["files"] if e["kind"] == "engine"]
        self.assertEqual([(e["name"], e["profile"]) for e in engines],
                         [("restic", "restic-0.19.1-ubos.1"), ("rustfs", "rustfs-1.0.7-ubos.2")])
        self.assertTrue(os.stat(os.path.join(self.out, "rustfs")).st_mode & stat.S_IXUSR)
        ap.verify(self.out)

    def test_manifest_is_canonical_and_reproducible(self):
        self.build()
        path = os.path.join(self.out, ap.MANIFEST)
        with open(path, "rb") as f:
            first = f.read()
        shutil.rmtree(self.out)
        self.build()
        with open(path, "rb") as f:
            self.assertEqual(first, f.read())

    def test_engine_digest_mismatch_rejected(self):
        with self.assertRaisesRegex(ap.PayloadError, "SHA-256"):
            self.build({"restic": self.engine("r", b"restic enginX")})
        self.assertFalse(os.path.exists(os.path.join(self.out, "restic")))

    def test_engine_size_mismatch_rejected(self):
        with self.assertRaisesRegex(ap.PayloadError, "Groesse"):
            self.build({"rustfs": self.engine("f", self.rustfs + b"x")})

    def test_engine_symlink_rejected(self):
        link = os.path.join(self.tmp, "link")
        os.symlink(self.engine("r", self.restic), link)
        with self.assertRaises(ap.PayloadError):
            self.build({"restic": link})

    def test_dirty_checkout_rejected(self):
        with open(os.path.join(self.repo, "deploy", "backends", "rustfs-active.conf"), "a") as f:
            f.write("x")
        with self.assertRaisesRegex(ap.PayloadError, "uncommittete"):
            self.build()

    def test_existing_output_rejected(self):
        os.mkdir(self.out)
        with self.assertRaises(FileExistsError):
            self.build()

    def test_verify_rejects_extra_file(self):
        self.build()
        open(os.path.join(self.out, "extra"), "w").close()
        with self.assertRaisesRegex(ap.PayloadError, "zuviel"):
            ap.verify(self.out)

    def test_verify_rejects_missing_file(self):
        self.build()
        os.unlink(os.path.join(self.out, "urbackupos-pool"))
        with self.assertRaisesRegex(ap.PayloadError, "fehlt"):
            ap.verify(self.out)

    def test_verify_rejects_altered_file(self):
        self.build()
        with open(os.path.join(self.out, "urbackupos-server"), "r+b") as f:
            f.write(b"B")
        with self.assertRaisesRegex(ap.PayloadError, "SHA-256"):
            ap.verify(self.out)

    def test_verify_rejects_symlink(self):
        self.build()
        target = os.path.join(self.out, "urbackupos-check")
        moved = os.path.join(self.tmp, "check")
        os.rename(target, moved)
        os.symlink(moved, target)
        with self.assertRaises(ap.PayloadError):
            ap.verify(self.out)

    def test_verify_rejects_non_canonical_manifest(self):
        manifest = self.build()
        with open(os.path.join(self.out, ap.MANIFEST), "w") as f:
            json.dump(manifest, f)
        with self.assertRaisesRegex(ap.PayloadError, "kanonisch"):
            ap.verify(self.out)

    def test_verify_rejects_missing_component_and_unknown_names(self):
        manifest = self.build()
        for change in (lambda m: m["files"].pop(0),
                       lambda m: m["files"].append({"name": "zz", "kind": "component", "sha256": "0" * 64, "bytes": 1}),
                       lambda m: m["files"][0].update(name="../x"),
                       lambda m: m.update(extra=1)):
            broken = json.loads(json.dumps(manifest))
            change(broken)
            with self.assertRaises(ap.PayloadError):
                ap.check_manifest(broken)

    def test_verify_requires_absolute_path(self):
        with self.assertRaises(ap.PayloadError):
            ap.verify("relative")


if __name__ == "__main__":
    unittest.main()
