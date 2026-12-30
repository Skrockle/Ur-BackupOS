import os
import subprocess
import tempfile
import time
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))


class Space(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.cache = os.path.join(self.tmp.name, "go-build")
        os.makedirs(os.path.join(self.cache, "0a"))
        self.put("README", 0, b"This directory holds cached build artifacts from the Go build system.\n")

    def put(self, name, hours, data=b"x" * (1 << 20)):
        path = os.path.join(self.cache, name)
        with open(path, "wb") as f:
            f.write(data)
        os.utime(path, (time.time() - hours * 3600,) * 2)
        return path

    def limit(self, gib):
        env = dict(os.environ, PATH=self.tmp.name + os.pathsep + os.environ["PATH"])
        go = os.path.join(self.tmp.name, "go")
        with open(go, "w") as f:
            f.write("#!/bin/sh\necho '%s'\n" % self.cache)
        os.chmod(go, 0o755)
        r = subprocess.run(["bash", os.path.join(HERE, "go-cache-limit.sh"), str(gib)], env=env, capture_output=True, text=True)
        self.assertEqual(r.returncode, 0, r.stderr)
        return r.stdout

    def test_small_cache_stays(self):
        old = self.put("0a/old-d", 100)
        self.limit(1)
        self.assertTrue(os.path.exists(old))

    def test_only_entries_no_running_job_can_use(self):
        old, day = self.put("0a/old-d", 4), self.put("0a/older-a", 30)
        used, other = self.put("0a/used-d", 2.6), self.put("trim.txt", 100)
        out = self.limit(0)
        self.assertFalse(os.path.exists(old) or os.path.exists(day))
        self.assertTrue(os.path.exists(used) and os.path.exists(other))
        self.assertIn("::warning::", out)

    def test_foreign_directory_stays(self):
        old = self.put("0a/old-d", 100)
        os.unlink(os.path.join(self.cache, "README"))
        self.limit(0)
        self.assertTrue(os.path.exists(old))

    def test_space(self):
        run = lambda gib: subprocess.run(["bash", os.path.join(HERE, "require-space.sh"), gib, self.tmp.name], capture_output=True, text=True)
        self.assertEqual(run("0").returncode, 0)
        r = run("1000000")
        self.assertEqual(r.returncode, 1)
        self.assertIn("Zu wenig Platz", r.stdout)


if __name__ == "__main__":
    unittest.main()
