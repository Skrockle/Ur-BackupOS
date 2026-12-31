"""Macht aus dem Ergebnis von rocky_update_watch.py einen Vorschlag in Gitea.

    rocky_update_propose.py prepare --found <verzeichnis> --api ... --repo ... [--again]
    rocky_update_propose.py publish --found <verzeichnis> --api ... --repo ... --summary <datei> --test passed|failed

`prepare` legt den Commit mit neuer Lockdatei auf dem aktuellen HEAD an. Steht der
gleiche Stand schon auf dem Branch und gab es dazu einen Pull Request (auch einen
geschlossenen), schreibt es "skip" nach <found>/next, sonst "build".
`publish` schiebt den Commit auf den Branch und legt den Pull Request an oder
erneuert ihn. Es gibt nur diesen einen Branch. Liegt dort ein Commit von jemand
anderem, bricht es ab. Es fuehrt nie zusammen.

Umgebung: TOKEN (Branch schieben), AUTOMATION_TOKEN (Pull Request, sonst TOKEN).
"""
import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import urllib.error
import urllib.request

BRANCH = "automation/rocky-packages"
NAME, MAIL = "Rocky-Update-Watcher", "noreply@git.gozdzik.online"
AGENT = "urbackupos-rocky-update-watch/1.0"
FILES = {"lock.json": "deploy/appliance/bundle-lock-rocky.json", "rocky.json": "deploy/appliance/rocky.json"}
FOOTER = """
Beim Prüfen hochgeladen: neue Pakete liegen einzeln und unverändert im öffentlichen Release `rocky-packages`, damit der Bau sie findet. Es ist noch keine Version von Ur-BackupOS daraus entstanden.

**Nicht geprüft:** Update von der vorigen Version, Pool, Backup und Wiederherstellung, echte Hardware. Die CI läuft auf diesem Branch nur, wenn jemand sie anstößt.

Nichts davon geht von selbst an Geräte: Nach dem Merge braucht es wie immer eine neue Version. Bringt sie ein neues shim oder GRUB mit, probiert das Gerät es nach dem Update beim nächsten Neustart aus; geht das nicht, bleibt das alte und die Updateseite sagt es.
"""


class ProposeError(Exception):
    pass


class Forge:
    def __init__(self, api, repo, token):
        if not re.fullmatch(r"https://[^/?#]+/api/v1|http://127\.0\.0\.1:\d+/api/v1", api):
            raise ProposeError("the API address must be https and end in /api/v1")
        self.base, self.token = f"{api}/repos/{repo}", token

    def call(self, method, path, data=None):
        request = urllib.request.Request(self.base + path, method=method, data=None if data is None else json.dumps(data).encode(),
                                         headers={"User-Agent": AGENT, "Authorization": "token " + self.token, "Content-Type": "application/json"})
        with urllib.request.urlopen(request, timeout=120) as response:
            return json.load(response)

    def pulls(self):
        """Alle Pull Requests dieses Branches, neueste zuerst."""
        found = []
        for page in range(1, 11):
            rows = self.call("GET", f"/pulls?state=all&sort=recentupdate&limit=50&page={page}")
            found += [r for r in rows if r["head"]["ref"] == BRANCH]
            if len(rows) < 50:
                break
        return found


def git(*args, token=None, check=True):
    env = dict(os.environ)
    for name in ("TOKEN", "AUTOMATION_TOKEN"):
        env.pop(name, None)
    if token:  # ueber die Umgebung, damit das Token auf keiner Befehlszeile steht
        env.update(GIT_CONFIG_COUNT="1", GIT_CONFIG_KEY_0="http.extraHeader", GIT_CONFIG_VALUE_0="Authorization: token " + token)
    run = subprocess.run(["git", *args], env=env, capture_output=True, text=True)
    if check and run.returncode != 0:
        raise ProposeError(f"git {args[0]} failed: {run.stderr.strip()[-300:]}")
    return run


def remote_branch(token):
    """Commit des Branches auf dem Server oder None; der Inhalt ist danach lokal."""
    line = git("ls-remote", "origin", "refs/heads/" + BRANCH, token=token).stdout.split()
    if not line:
        return None
    git("fetch", "-q", "origin", "refs/heads/" + BRANCH, token=token)
    return line[0]


def foreign(commit, base):
    """Commits auf dem Branch, die nicht von hier stammen."""
    rows = git("log", "--format=%H %ae %ce", f"{base}..{commit}").stdout.splitlines()
    return [r.split()[0] for r in rows if r.split()[1:] != [MAIL, MAIL]]


def same(commit, found):
    for source, target in FILES.items():
        have = git("show", f"{commit}:{target}", check=False)
        with open(os.path.join(found, source), encoding="utf-8") as f:
            if have.returncode != 0 or have.stdout != f.read():
                return False
    return True


def prepare(found, forge, token, again):
    commit = remote_branch(token)
    if commit:
        strange = foreign(commit, "HEAD")
        if strange:
            raise ProposeError(f"{BRANCH} holds a commit of somebody else ({strange[0][:12]}); merge or delete the branch first")
        if not again and same(commit, found) and any(p["head"]["sha"] == commit for p in forge.pulls()):
            return "skip"
    for source, target in FILES.items():
        shutil.copyfile(os.path.join(found, source), target)
    git("add", *FILES.values())
    with open(os.path.join(found, "title"), encoding="utf-8") as f:
        title = f.read().strip()
    git("-c", "user.name=" + NAME, "-c", "user.email=" + MAIL, "commit", "-q", "-m", title + " (#33)")
    return "build"


def publish(found, forge, token, summary, passed, run_url):
    commit = remote_branch(token)
    if commit and foreign(commit, "HEAD^"):
        raise ProposeError(f"{BRANCH} got a commit of somebody else during the test; nothing pushed")
    git("push", f"--force-with-lease=refs/heads/{BRANCH}:{commit or ''}", "origin", "HEAD:refs/heads/" + BRANCH, token=token)
    with open(os.path.join(found, "title"), encoding="utf-8") as f:
        title = f.read().strip()
    if not passed:
        title = "WIP: Test fehlgeschlagen: " + title  # "WIP:" ist in Gitea ein Entwurf
    with open(os.path.join(found, "body.md"), encoding="utf-8") as f:
        body = f.read()
    body += f"\n## Test\n\n{summary.strip()}\n" + (f"\n[Protokoll des Laufs]({run_url})\n" if run_url else "") + FOOTER
    opened = [p for p in forge.pulls() if p["state"] == "open"]
    if opened:
        number = opened[0]["number"]
        forge.call("PATCH", f"/pulls/{number}", {"title": title, "body": body})
    else:
        number = forge.call("POST", "/pulls", {"title": title, "body": body, "head": BRANCH, "base": "main"})["number"]
    return number


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("step", choices=("prepare", "publish"))
    for name in ("found", "api", "repo"):
        parser.add_argument("--" + name, required=True)
    parser.add_argument("--again", action="store_true", help="auch einen schon vorgeschlagenen Stand neu bauen")
    parser.add_argument("--summary")
    parser.add_argument("--test", choices=("passed", "failed"))
    parser.add_argument("--run-url", default="")
    args = parser.parse_args(argv)
    token = os.environ.get("TOKEN", "")
    try:
        if not token:
            raise ProposeError("TOKEN is missing")
        forge = Forge(args.api, args.repo, os.environ.get("AUTOMATION_TOKEN") or token)
        if args.step == "prepare":
            step = prepare(args.found, forge, token, args.again)
            with open(os.path.join(args.found, "next"), "w", encoding="utf-8") as f:
                f.write(step + "\n")
            print("Schon vorgeschlagen, nichts zu tun" if step == "skip" else "Neuer Stand, wird gebaut und getestet")
        else:
            if not args.summary or not args.test:
                raise ProposeError("publish needs --summary and --test")
            with open(args.summary, encoding="utf-8") as f:
                number = publish(args.found, forge, token, f.read(), args.test == "passed", args.run_url)
            print(f"Pull Request #{number}")
    except (ProposeError, OSError, ValueError, KeyError) as err:
        print("error:", err, file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
