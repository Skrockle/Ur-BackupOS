"""Offline selection checks: fake commands record intent, never run CI tests."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).with_name("ci-targeted.sh").resolve()


class SelectionTests(unittest.TestCase):
    def run_selection(self, paths, fail=""):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            changed = root / "changed"
            changed.write_text(paths)
            log = root / "calls"
            for name in ("go", "bash"):
                command = root / name
                command.write_text(
                    "#!/bin/sh\nprintf '%s\\n' \"$(basename \"$0\") $*\" >> \"$CALLS\"\n"
                    "case \"$*\" in *\"$FAIL_MATCH\"*) [ -z \"$FAIL_MATCH\" ] || exit 9;; esac\n"
                )
                command.chmod(0o755)
            env = {**os.environ, "PATH": tmp + os.pathsep + os.environ["PATH"],
                   "CALLS": str(log), "FAIL_MATCH": fail}
            result = subprocess.run(["/bin/bash", str(SCRIPT), str(changed)], env=env,
                                    text=True, capture_output=True, check=False)
            return result.returncode, log.read_text().splitlines() if log.exists() else []

    def test_full_suite_does_not_repeat_specific_packages(self):
        rc, calls = self.run_selection("scripts/probe.py\ninternal/jobs/runner.go\ninternal/state/a.go\n")
        self.assertEqual((rc, calls), (0, ["go test -race -count=1 -timeout=20m ./..."]))

    def test_browser_still_runs_with_full_suite(self):
        rc, calls = self.run_selection("go.mod\ninternal/server/a.go\n")
        self.assertEqual((rc, calls), (0, ["go test -race -count=1 -timeout=20m ./...",
                         "go test -count=1 ./internal/server", "bash tools/browser-probe.sh"]))

    def test_individual_packages_and_documentation(self):
        rc, calls = self.run_selection("internal/jobs/a.go\ninternal/restic/a.go\ndocs/a.md\n")
        self.assertEqual((rc, calls), (0, ["go test -race -count=1 -timeout=20m ./internal/jobs",
                                         "go test -race -count=1 -timeout=20m ./internal/restic"]))
        self.assertEqual(self.run_selection("docs/a.md\n"), (0, []))

    def test_empty_and_security_paths_are_fail_closed(self):
        for paths in ("", "internal/pki/a.go\n", "unknown.file\n"):
            with self.subTest(paths=paths):
                self.assertEqual(self.run_selection(paths), (0, ["go test -race -count=1 -timeout=20m ./..."]))

    def test_failure_survives_later_success(self):
        rc, calls = self.run_selection("go.mod\ninternal/server/a.go\n", "./...")
        self.assertEqual(rc, 9)
        self.assertEqual(len(calls), 3)


if __name__ == "__main__":
    unittest.main()
