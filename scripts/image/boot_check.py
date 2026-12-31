"""Bewertet die Ausgabe von boot-test.sh: boot_check.py <ergebnisverzeichnis> <std|secureboot>.

Schreibt result.json und beendet sich nur bei einem gesunden Start mit 0.
"""
import json
import os
import re
import sys

# Bekannte, harmlose Ablehnung: systemd-tmpfiles fragt nach sys_ptrace, bekommt es
# nicht und arbeitet weiter. Sie stand schon im Image 0.9.1.
KNOWN_AVC = re.compile(r'denied\s+\{ sys_ptrace \} for .*comm="systemd-tmpfile".*scontext=system_u:system_r:systemd_tmpfiles_t:s0 '
                       r'tcontext=system_u:system_r:systemd_tmpfiles_t:s0 tclass=capability\b')
ANSI = re.compile(r"\x1b\[[0-9;?!]*[A-Za-z]")
MARKERS = (
    ("Dienstebereich eingehängt", r"UBOS-IMAGE-BOOT-OK ubos\.slot=A services=/dev/\w+"),
    ("SELinux erzwingend, root gesperrt, Firewall an, SSH aus",
     r"UBOS-IMAGE-HARDENING selinux=Enforcing rootpw=L nft_input_drop=1 sshd=inactive sshsockets=0 "),
    ("Server läuft", r"UBOS-IMAGE-PAYLOAD user=urbackupos .*\bsetup=success config=ja server_state=active\b"),
)


def check(serial, http, page, mode):
    """Liste der Fehler; leer heisst gesund."""
    text = ANSI.sub("", serial).replace("\r", "")
    problems = [f"fehlt: {name}" for name, pattern in MARKERS if not re.search(pattern, text)]
    if mode == "secureboot" and "Secure boot enabled" not in text:
        problems.append("Secure Boot ist nicht aktiv")
    problems += ["Unit fehlgeschlagen: " + line.split("]", 1)[1].strip()[:200] for line in text.splitlines() if "[FAILED]" in line]
    problems += ["SELinux: " + line[line.index("avc:"):][:300] for line in text.splitlines()
                 if re.search(r"avc:\s+denied", line) and not KNOWN_AVC.search(line)]
    if re.search(r"kernel panic|emergency mode", text, re.I):
        problems.append("Kernel-Panik oder Notbetrieb")
    if http.strip() != "200" or 'name="username"' not in page:
        problems.append(f"Weboberfläche antwortet nicht wie erwartet (HTTP {http.strip()[:3] or 'keine Antwort'})")
    return problems


def read(directory, name):
    try:
        with open(os.path.join(directory, name), encoding="utf-8", errors="replace") as f:
            return f.read()
    except FileNotFoundError:
        return ""


def main(directory, mode):
    run = read(directory, "run").strip()
    problems = check(read(directory, "serial.log"), read(directory, "http"), read(directory, "setup.html"), mode)
    with open(os.path.join(directory, "result.json"), "w", encoding="utf-8") as f:
        json.dump({"ok": not problems, "run": run, "problems": problems}, f, indent=2, ensure_ascii=False)
    print(("Start gesund" if not problems else "Start NICHT gesund"), f"({run})")
    for p in problems:
        print(" -", p)
    return 1 if problems else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1], sys.argv[2]))
