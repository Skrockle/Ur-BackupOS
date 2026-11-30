"""Portable pin-selection and AP36 evidence tests."""
import importlib.util
import itertools
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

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
            profile=profile, upstream_version=version, distribution="local-patched-build",
            binary_sha256="b" * 64, binary_bytes=42, patch_file=f"{profile}.patch",
            patch_sha256="c" * 64, cargo_lock_sha256="d" * 64,
            upstream_commit="e" * 40, source_tree="f" * 40)))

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


    def test_unknown_distribution_is_rejected(self):
        path = self.directory / "rustfs-1.0.7-ubos.2.json"
        pin = json.loads(path.read_text())
        pin["distribution"] = "unknown"
        path.write_text(json.dumps(pin))
        with self.assertRaisesRegex(SystemExit, "aktiver.*Pin"):
            self.watch.pinned_version(self.directory)

    def test_patched_manifest_cannot_be_relabelled_as_release(self):
        path = self.directory / "rustfs-1.0.7-ubos.2.json"
        pin = json.loads(path.read_text())
        pin["distribution"] = "release-binary"
        path.write_text(json.dumps(pin))
        with self.assertRaisesRegex(SystemExit, "aktiver.*Pin"):
            self.watch.pinned_version(self.directory)

    def test_symlinked_selector_is_rejected(self):
        path = self.directory / "rustfs-active.conf"
        path.rename(self.directory / "other.conf")
        path.symlink_to(self.directory / "other.conf")
        with self.assertRaisesRegex(SystemExit, "aktiver.*Pin"):
            self.watch.pinned_version(self.directory)

    def test_symlinked_manifest_is_rejected(self):
        path = self.directory / "rustfs-1.0.7-ubos.2.json"
        path.rename(self.directory / "other.json")
        path.symlink_to(self.directory / "other.json")
        with self.assertRaisesRegex(SystemExit, "aktiver.*Pin"):
            self.watch.pinned_version(self.directory)


class LabGuardTest(unittest.TestCase):
    def setUp(self):
        self.qual = load("qualify-rustfs-ap36.py")
        self.shared = "24 1 8:1 / / rw shared:1 - xfs /dev/vda1 rw\n"
        self.private = "24 1 8:1 / / rw - xfs /dev/vda1 rw\n"

    def test_kernel_mapper_is_found_without_any_udev_node(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for ident, name in (("dm-1", "system"), ("dm-2", "fixture")):
                base = root / ident
                (base / "dm").mkdir(parents=True)
                (base / "dm/name").write_text(name + "\n")
                (base / "dev").write_text("253:" + ident[-1] + "\n")
            self.assertEqual(self.qual.kernel_mapper("fixture", root), root / "dm-2")
            self.assertIsNone(self.qual.kernel_mapper("not-there", root))

    def test_stop_during_server_cleanup_still_kills_and_reaps(self):
        qual = self.qual
        calls = []

        class Child:
            def poll(self):
                return None

            def terminate(self):
                calls.append("term")

            def kill(self):
                calls.append("kill")

            def wait(self, timeout):
                calls.append(timeout)
                if timeout == 8:
                    qual.interrupts.stop(None, None)
                    raise qual.s.TimeoutExpired("fixture", timeout)

        with patch.object(qual.s, "Popen", return_value=Child()):
            with self.assertRaisesRegex(SystemExit, "interrupted"):
                with qual.server_process(["fixture"]):
                    pass
        self.assertEqual(calls, ["term", 8, "kill", 4])

    def test_shared_namespace_is_not_private(self):
        with self.assertRaisesRegex(ValueError, "private"):
            self.qual.require_private_lab(self.qual.parse_mountinfo(self.shared))

    def test_invalid_mountinfo_cannot_imply_absence(self):
        with self.assertRaisesRegex(ValueError, "mountinfo"):
            self.qual.parse_mountinfo(self.private + "truncated")

    def test_fixture_bind_blocks_deletion(self):
        rows = self.qual.parse_mountinfo(self.private +
            "25 24 8:9 /orig-pr79.abc /opt/ubos-lab/scratch/slot0 rw - xfs /dev/dm-2 rw\n")
        with self.assertRaisesRegex(ValueError, "detached"):
            self.qual.require_detached(rows, Path("/opt/ubos-lab/scratch/disk0/orig-pr79.abc"), "8:9", Path("/orig-pr79.abc"))

    def test_same_digest_does_not_prove_upgrade(self):
        with self.assertRaisesRegex(ValueError, "distinct"):
            self.qual.verify_upgrade_artifacts("a" * 64, "a" * 64)

    def test_failed_target_pool_does_not_prove_rebalance(self):
        row = dict(id=0, status="Completed", stopping=False, lastError=None,
                   cleanupWarnings={"count": 0}, progress={"objects": 2, "bytes": 20})
        self.qual.verify_rebalance([row, dict(row, id=1, status="None", progress=None)])
        with self.assertRaisesRegex(ValueError, "rebalance"):
            self.qual.verify_rebalance([row, dict(row, id=1, status="Failed", progress=None)])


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
