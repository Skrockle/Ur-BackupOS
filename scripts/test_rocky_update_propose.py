import http.server
import json
import os
import subprocess
import sys
import tempfile
import threading
import unittest

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, os.path.join(HERE, "image"))

import boot_check  # noqa: E402
import rocky_update_propose as propose  # noqa: E402


class Forge(http.server.BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, body):
        body = json.dumps(body).encode()
        self.send_response(200)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        self.reply(self.server.pulls)

    def write(self):
        data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.calls.append((self.command, self.path.rsplit("/", 1)[1], data))
        self.reply({"number": 5})

    do_POST = do_PATCH = write


class ProposeTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.tmp = tmp.name
        self.server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Forge)
        self.server.pulls, self.server.calls = [], []
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        self.forge = propose.Forge(f"http://127.0.0.1:{self.server.server_port}/api/v1", "o/r", "t")
        origin, work = os.path.join(self.tmp, "origin.git"), os.path.join(self.tmp, "work")
        self.sh("init", "-q", "--bare", "-b", "main", origin, cwd=self.tmp)
        self.sh("init", "-q", "-b", "main", work, cwd=self.tmp)
        self.work = work
        self.sh("remote", "add", "origin", origin)
        for target in propose.FILES.values():
            os.makedirs(os.path.dirname(os.path.join(work, target)), exist_ok=True)
            self.write(os.path.join(work, target), "old\n")
        self.sh("add", "-A")
        self.commit("start", "someone@example.invalid")
        self.sh("push", "-q", "origin", "main")
        self.found = os.path.join(self.tmp, "found")
        os.mkdir(self.found)
        self.state("new")
        here = os.getcwd()
        os.chdir(work)
        self.addCleanup(os.chdir, here)

    def write(self, path, text):
        with open(path, "w") as f:
            f.write(text)

    def state(self, text):
        for name in propose.FILES:
            self.write(os.path.join(self.found, name), text + "\n")
        self.write(os.path.join(self.found, "title"), f"Rocky-Pakete: {text}\n")
        self.write(os.path.join(self.found, "body.md"), "Liste\n")

    def sh(self, *args, cwd=None):
        return subprocess.run(["git", *args], cwd=cwd or self.work, check=True, capture_output=True, text=True).stdout.strip()

    def commit(self, message, mail):
        self.sh("-c", "user.name=x", "-c", "user.email=" + mail, "commit", "-q", "--allow-empty", "-m", message)

    def fresh(self):
        self.sh("checkout", "-q", "--detach", "origin/main")

    def round(self, passed=True, again=False):
        self.fresh()
        step = propose.prepare(self.found, self.forge, "t", again)
        if step == "build":
            propose.publish(self.found, self.forge, "t", "- gesund", passed, "https://run")
        return step

    def head(self):
        return self.sh("ls-remote", "origin", "refs/heads/" + propose.BRANCH).split()[0]

    def pull(self, state="open"):
        return {"number": 9, "state": state, "head": {"ref": propose.BRANCH, "sha": self.head()}}

    def test_first_proposal(self):
        self.assertEqual(self.round(), "build")
        method, path, data = self.server.calls[0]
        self.assertEqual((method, path, data["title"], data["base"], data["head"]), ("POST", "pulls", "Rocky-Pakete: new", "main", propose.BRANCH))
        self.assertIn("- gesund", data["body"])
        self.assertEqual(self.sh("show", self.head() + ":deploy/appliance/rocky.json"), "new")
        self.assertEqual(self.sh("rev-list", "--count", f"main..{self.head()}"), "1")

    def test_failed_test_becomes_a_draft(self):
        self.round(passed=False)
        self.assertTrue(self.server.calls[0][2]["title"].startswith("WIP: Test fehlgeschlagen"))

    def test_same_state_is_proposed_once_even_after_closing(self):
        self.round()
        for state in ("open", "closed"):
            self.server.pulls = [self.pull(state)]
            self.assertEqual(self.round(), "skip")
        self.assertEqual(len(self.server.calls), 1)
        self.assertEqual(self.round(again=True), "build")

    def test_same_state_without_pull_request_is_tried_again(self):
        self.round()
        self.assertEqual(self.round(), "build")

    def test_newer_state_renews_branch_and_pull_request(self):
        self.round()
        self.server.pulls = [self.pull()]
        self.state("newer")
        self.assertEqual(self.round(), "build")
        self.assertEqual(self.server.calls[1][:2], ("PATCH", "9"))
        self.assertEqual(self.sh("show", self.head() + ":deploy/appliance/rocky.json"), "newer")
        self.assertEqual(self.sh("rev-list", "--count", f"main..{self.head()}"), "1")

    def test_commit_of_somebody_else_is_kept(self):
        self.round()
        self.commit("von Hand", "someone@example.invalid")
        self.sh("push", "-q", "origin", "HEAD:refs/heads/" + propose.BRANCH)
        before = self.head()
        self.state("newer")
        for again in (False, True):
            with self.assertRaises(propose.ProposeError):
                self.round(again=again)
        self.assertEqual(self.head(), before)

    def test_commit_arriving_during_the_test_is_kept(self):
        self.fresh()
        propose.prepare(self.found, self.forge, "t", False)
        mine = self.sh("rev-parse", "HEAD")
        self.fresh()
        self.commit("von Hand", "someone@example.invalid")
        self.sh("push", "-q", "origin", "HEAD:refs/heads/" + propose.BRANCH)
        before = self.head()
        self.sh("checkout", "-q", mine)
        with self.assertRaises(propose.ProposeError):
            propose.publish(self.found, self.forge, "t", "", True, "")
        self.assertEqual(self.head(), before)
        self.assertEqual(self.server.calls, [])


class BootCheckTest(unittest.TestCase):
    GOOD = ("[    0.0] secureboot: Secure boot enabled\n"
            "UBOS-IMAGE-BOOT-OK ubos.slot=A services=/dev/vda4\r\n"
            "\x1b[!p\x1b[6nUBOS-IMAGE-HARDENING selinux=Enforcing rootpw=L nft_input_drop=1 sshd=inactive sshsockets=0 svclabel=var_t\n"
            "UBOS-IMAGE-PAYLOAD user=urbackupos ctx=initrc_t files=20 setup=success config=ja server_state=active rustfs=enabled/no\n"
            '[ 15.6] audit: type=1400 audit(1.2:3): avc:  denied  { sys_ptrace } for  pid=703 comm="systemd-tmpfile" capability=19  '
            "scontext=system_u:system_r:systemd_tmpfiles_t:s0 tcontext=system_u:system_r:systemd_tmpfiles_t:s0 tclass=capability permissive=0\n")
    PAGE = '<input name="username">'

    def problems(self, serial=GOOD, http="200\n", page=PAGE, mode="secureboot"):
        return boot_check.check(serial, http, page, mode)

    def test_healthy(self):
        self.assertEqual(self.problems(), [])

    def test_every_marker_counts(self):
        for old, new in (("BOOT-OK", "X"), ("selinux=Enforcing", "selinux=Permissive"), ("nft_input_drop=1", "nft_input_drop=0"),
                         ("server_state=active", "server_state=failed"), ("boot enabled", "boot disabled")):
            self.assertEqual(len(self.problems(self.GOOD.replace(old, new))), 1, old)
        self.assertEqual(len(self.problems("")), 4)

    def test_other_problems(self):
        for line in ("[\x1b[0;1;31mFAILED\x1b[0m] Failed to start foo.service", "Kernel panic - not syncing: x",
                     'avc:  denied  { read } for  pid=1 comm="systemd-tmpfile" scontext=a tcontext=b tclass=file',
                     'avc:  denied  { sys_ptrace } for  pid=1 comm="evil" scontext=a tcontext=b tclass=capability'):
            self.assertEqual(len(self.problems(self.GOOD + line + "\n")), 1, line)

    def test_web_page(self):
        for http, page in (("", ""), ("000", ""), ("500", self.PAGE), ("200", "<p>Wartung</p>")):
            self.assertEqual(len(self.problems(http=http, page=page)), 1)


class ScriptTest(unittest.TestCase):
    def test_container_tool_can_be_started(self):
        # container-build.sh ruft es direkt auf, nicht ueber bash.
        self.assertTrue(os.access(os.path.join(HERE, "image", "keep-image.sh"), os.X_OK))


if __name__ == "__main__":
    unittest.main()
