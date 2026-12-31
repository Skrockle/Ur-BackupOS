"""Bewusst ausgelassene Abhaengigkeiten (deploy/appliance/packages-omit.txt).

Als Programm vergleicht es die offenen Anforderungen einer RPM-Datenbank mit der
Datei und endet nur dann mit 0, wenn beide genau uebereinstimmen:

    LC_ALL=C rpm --root <slot> -Va --nofiles --nodigest --nosignature --noscripts \\
      | python3 -I scripts/rocky_omit.py deploy/appliance/packages-omit.txt
"""
import collections
import re
import sys

NAME = r"[A-Za-z0-9][A-Za-z0-9._+-]*"
LINE = re.compile(rf"({NAME})\s+(\S+)\s+({NAME})\s+#\s*(\S.*)")
HEADER = re.compile(r"Unsatisfied dependencies for \S+:")
UNMET = re.compile(rf"\s+(\S+)(?: [<>=]+ \S+)? is needed by \(installed\) ({NAME})-[^-\s]+-[^-\s]+")

Omit = collections.namedtuple("Omit", "package capability needed_by reason")


class OmitError(Exception):
    pass


def parse_omit(path):
    entries, seen = [], set()
    with open(path, encoding="utf-8") as f:
        for number, raw in enumerate(f, 1):
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            m = LINE.fullmatch(line)
            if not m:
                raise OmitError(f"line {number} is not '<package> <capability> <needed by> # <reason>'")
            entry = Omit(*m.groups())
            if (entry.needed_by, entry.capability) in seen:
                raise OmitError(f"line {number} repeats {entry.capability} for {entry.needed_by}")
            seen.add((entry.needed_by, entry.capability))
            entries.append(entry)
    return entries


def check_unmet(output, omit):
    """Prueft die Ausgabe von rpm; jede unbekannte Zeile ist ein Fehler."""
    found = set()
    for line in output.splitlines():
        if not line.strip() or HEADER.fullmatch(line):
            continue
        m = UNMET.fullmatch(line)
        if not m:
            raise OmitError("unexpected: " + line.strip())
        found.add((m.group(2), m.group(1)))
    allowed = {(o.needed_by, o.capability) for o in omit}
    problems = [f"{who} requires {cap}, which is missing" for who, cap in sorted(found - allowed)]
    problems += [f"{who} no longer misses {cap}" for who, cap in sorted(allowed - found)]
    if problems:
        raise OmitError("; ".join(problems))


def main(argv):
    if len(argv) != 2:
        print("usage: rocky_omit.py <packages-omit.txt>", file=sys.stderr)
        return 2
    try:
        omit = parse_omit(argv[1])
        check_unmet(sys.stdin.read(), omit)
    except (OmitError, OSError) as err:
        print("error:", err, file=sys.stderr)
        return 1
    print(f"Offene Anforderungen: nur die {len(omit)} bewusst ausgelassenen")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
