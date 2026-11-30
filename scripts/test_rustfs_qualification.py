"""Portable pin-selection and AP36 evidence tests."""
import importlib.util
import itertools
import json
from pathlib import Path
import tempfile
import unittest

SCRIPTS = Path(__file__).resolve().parent


def load(filename):
    spec = importlib.util.spec_from_file_location("tested", SCRIPTS / filename)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


class ActivePinTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.directory = Path(tmp.name)
        self.watch = load("engine-pin-watch.py")
        self.manifest("rustfs-1.0.7-ubos.2", "1.0.7")
        (self.directory / "rustfs-active.conf").write_text("rustfs-1.0.7-ubos.2\n")

    def manifest(self, profile, version):
        (self.directory / f"{profile}.json").write_text(json.dumps(dict(
            format=1, name="rustfs", status="development-only", platform="linux/amd64",
            profile=profile, upstream_version=version, binary_sha256="b" * 64, binary_bytes=42)))

    def test_higher_proposal_does_not_hide_released_update(self):
        self.manifest("rustfs-1.0.8-ubos.1", "1.0.8")
        self.assertEqual(self.watch.pinned_version(self.directory), "1.0.7")

    def test_missing_selected_manifest_fails_closed(self):
        (self.directory / "rustfs-1.0.7-ubos.2.json").unlink()
        self.manifest("rustfs-1.0.8-ubos.1", "1.0.8")
        with self.assertRaisesRegex(SystemExit, "aktiver.*Pin"):
            self.watch.pinned_version(self.directory)

    def test_selector_cannot_leave_backend_directory(self):
        (self.directory / "rustfs-active.conf").write_text("../rustfs-1.0.7-ubos.2\n")
        with self.assertRaisesRegex(SystemExit, "aktiver.*Pin"):
            self.watch.pinned_version(self.directory)


class EvidenceTest(unittest.TestCase):
    def setUp(self):
        self.qual = load("qualify-rustfs-ap36.py")
        self.digest = "a" * 64
        self.rows = [dict(pair=list(pair), artifact=self.digest, complete=True, checked_restore=True,
                          states=["completed"], snapshot=f"{i:064x}",
                          before={name: [True] * 8 for name in self.qual.METADATA},
                          empty={name: [False, False] for name in self.qual.METADATA},
                          after={name: [True, True] for name in self.qual.METADATA})
                     for i, pair in enumerate(itertools.combinations(range(8), 2), 1)]

    def test_all_pairs_bound_to_one_binary(self):
        self.assertEqual(self.qual.validate_matrix(self.rows, self.digest), self.rows)

    def test_committed_matrix_matches_the_1_0_7_profile(self):
        root = SCRIPTS.parent
        pin = json.loads((root / "deploy/backends/rustfs-1.0.7-ubos.2.json").read_text())
        evidence = root / "docs/development/evidence/2026-11-30-ap36-rustfs-1.0.7-matrix.json"
        self.assertEqual(len(self.qual.validate_matrix(json.loads(evidence.read_text()), pin["binary_sha256"])), 28)

    def test_completed_and_restore_do_not_excuse_missing_iam(self):
        self.rows[0]["after"]["config/iam/format.json"] = [True, False]
        with self.assertRaisesRegex(ValueError, "IAM|metadata"):
            self.qual.validate_matrix(self.rows, self.digest)

    def test_duplicate_pair_cannot_fill_missing_pair(self):
        self.rows[-1]["pair"] = self.rows[0]["pair"]
        with self.assertRaisesRegex(ValueError, "pair"):
            self.qual.validate_matrix(self.rows, self.digest)

    def test_other_binary_is_rejected(self):
        self.rows[-1]["artifact"] = "b" * 64
        with self.assertRaisesRegex(ValueError, "artifact"):
            self.qual.validate_matrix(self.rows, self.digest)


if __name__ == "__main__":
    unittest.main()
