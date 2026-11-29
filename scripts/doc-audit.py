#!/usr/bin/env python3
"""Dokumentations-Audit: gebrochene relative Links und REQ-/SEC-IDs ohne Definition.

Prueft vor dem Commit alle Markdown-Dateien im Repository:
  1. Relative Markdown-Links (auch Bilder) muessen auf existierende Dateien zeigen
     (Fragmente werden abgeschnitten; externe URLs und reine Anker werden uebersprungen).
  2. REQ-*/SEC-*-Referenzen muessen eine Definition im Anforderungs- bzw.
     Sicherheitskatalog haben (Tabelleneintrag in der ersten Spalte).

Exit 1 bei Befunden. Keine Analyse von Produktinhalten, keine Netzwerkzugriffe.
"""

import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
REQ_FILES = (
    os.path.join(ROOT, "docs", "requirements", "software-requirements.md"),
    os.path.join(ROOT, "docs", "security", "security-requirements.md"),
)
LINK_RE = re.compile(r"\[[^\]]*\]\(([^)\s]+)\)")
ID_RE = re.compile(r"\b((?:REQ|SEC)-[A-Z]+(?:-[0-9]+)?)\b")
DEF_LINE_RE = re.compile(r"^\|\s*((?:REQ|SEC)-[A-Z]+(?:-[0-9]+)?)\s*\|")


def markdown_files():
    for dirpath, dirnames, filenames in os.walk(ROOT):
        dirnames[:] = [d for d in dirnames if d not in (".git", ".build", "node_modules")]
        for name in sorted(filenames):
            if name.endswith(".md"):
                yield os.path.join(dirpath, name)


def strip_fenced(text):
    """Entfernt abgeschlossene Codebloecke, damit Beispiele nicht geprueft werden."""
    out, fence = [], False
    for line in text.splitlines():
        if line.lstrip().startswith("```"):
            fence = not fence
            out.append("")
            continue
        out.append("" if fence else line)
    return "\n".join(out)


def defined_ids():
    ids = set()
    for path in REQ_FILES:
        if not os.path.exists(path):
            continue
        with open(path, encoding="utf-8") as f:
            for line in f:
                m = DEF_LINE_RE.match(line)
                if m:
                    ids.add(m.group(1))
    return ids


def main():
    broken, undefined = [], []
    ids = defined_ids()
    seen_refs = {}
    for path in markdown_files():
        rel = os.path.relpath(path, ROOT)
        with open(path, encoding="utf-8") as f:
            text = strip_fenced(f.read())
        base = os.path.dirname(path)
        for m in LINK_RE.finditer(text):
            target = m.group(1)
            if target.startswith(("http://", "https://", "mailto:", "#")):
                continue
            file_part = target.split("#", 1)[0]
            if not file_part:
                continue
            resolved = os.path.normpath(os.path.join(base, file_part))
            if not os.path.exists(resolved):
                broken.append(f"{rel}: gebrochener Link -> {target}")
        for m in ID_RE.finditer(text):
            seen_refs.setdefault(m.group(1), rel)
    for ref, first_file in sorted(seen_refs.items()):
        # Familien-Kurzform (z.B. "REQ-MON" statt "REQ-MON-001..005") zaehlt als Referenz,
        # wenn ein definiertes ID mit dem Praefix beginnt.
        if ref in ids or any(d.startswith(ref + "-") for d in ids):
            continue
        undefined.append(f"{first_file}: {ref} referenziert ohne Definition")
    if broken:
        print("Gebrochene relative Links:")
        for line in broken:
            print("  -", line)
    if undefined:
        print("REQ-/SEC-IDs ohne Definition:")
        for line in undefined:
            print("  -", line)
    if not broken and not undefined:
        print(f"doc-audit: OK ({sum(1 for _ in markdown_files())} Markdown-Dateien geprueft)")
        return 0
    return 1


if __name__ == "__main__":
    sys.exit(main())
