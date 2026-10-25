# Native development updates Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Automatische verifizierte GitHub-Entwicklungsupdates früh nutzbar machen, nativ und aus der gemeinsamen Go-Codebasis.

**Architecture:** Gepinnte TUF-Bibliothek, getrenntes Publisherprogramm und gemeinsamer Updaterkern. Privater GitHub-Prereleasekanal; keine Backupdaten-/Backendmigration. Lokaler Installationszeiger aktiviert vollständige eigene Programmsätze nach Verifikation und Healthcheck.

**Tech Stack:** Go 1.27.3, go-tuf/v2 v2.4.2, vorhandene CI, native systemd-User-Timerintegration.

**Spec:** [Sicherheitsentscheidung und Design](../../architecture/2026-10-25-native-development-updates.md); REQ-ARCH-001/002/003, REQ-OPS-001/002/004, SEC-001/003/006/008/011/018/020/021.

## Global Constraints

- Ausschließlich explizit aktivierter Entwicklungskanal im privaten Benutzerprefix. Keine produktiven Daten, Host-root, Container oder Paket-/Schema-/Backupformatupdates.
- TUF-Verifikation ohne UnsafeLocalMode oder Signatur-/TLS-Bypass. Offline-Rootkey nie zu GitHub; Onlinekeys nie in PR-Jobs, Quellcode oder Diagnosen.
- Feste Komponenten urbackupos-check und urbackupos-update, Plattformen der bisherigen fünf Cross-Builds. Native Aktivierung zuerst Linux/macOS, Windows noch keine Installationsfreigabe.
- Kein automatischer Merge oder öffentliches Repository. Neuer Workflow auf main erst nach geprüfter Integration aktiv; fehlende Schlüssel blockieren sicher.

## Review Focus

- Partielle/unterbrochene Updates dürfen aktuellen Programmsatz nicht ersetzen.
- Untrusted Assetnamen, Redirects, Secrets, Pfade und übergroße Antworten dürfen Grenzen nicht verlassen.
- Veraltete Metadaten und lokaler Rückfall dürfen Antirollback nicht zurücksetzen.
- Unterschiedliche Builds/Plattformen dürfen kein gemeinsames aktiviertes Release ergeben.
- CLI, Publisher und zukünftige Dienste müssen gemeinsame Go-Verträge statt kopierter Regeln nutzen.

## Task 1: Gemeinsamer Releasevertrag und TUF-Publisher

**Files:** `internal/buildinfo/`, `internal/updates/repository.go`, zugehörige Tests; `cmd/urbackupos-release/`; vorhandene Checker-CLI.
**Interfaces:** TUF-root/targets/snapshot/timestamp, feste Targetnamen und gemeinsame Buildidentität. Initialisierung erzeugt separaten Offline-Rootkey und Onlinekeybundle in ausschließlich neuen geschützten lokalen Dateien.

- [x] Tests für vollständigen signierten Plattform-/Komponentensatz und abgewiesene ungültige Eingaben schreiben; RED beobachten.
- [x] Native TUF-APIs und gemeinsame Identitätsausgabe implementieren; GREEN, passende Negativtests und Vet.
- [x] Publisher-CLI mit begrenzten Dateien und ohne Secretargumente/-ausgaben anbinden; Änderungen committen.

## Task 2: GitHub-Verifikation und native Aktivierung

**Files:** `internal/updates/` GitHubtransport, TUF-Client, lokale Installation/Locks/Tests; `cmd/urbackupos-update/`.
**Interfaces:** Consumes Task 1 targets/custom identity; produces `sync` und lokalen `rollback` im eigenen Prefix. Kein Dienst-/Backendupdate.

- [x] Synthetische native TUF-Integration und Sicherheitsnegativtests zuerst RED.
- [x] Begrenzten GitHubtransport, persistente Verifikation, gemeinsamen Programmsatz, exklusiven Lock, Healthcheck und atomare Aktivierung implementieren.
- [x] Manipulation, Ablauf, Replay, Plattform, Abbruch vor Aktivierung und lokaler Rückfall prüfen; echten lokal gebauten Programmsatz installieren/rücksetzen; committen.

## Task 3: Automatischer GitHub-Kanal und Entwicklungsbetrieb

**Files:** `Makefile`, `.github/workflows/development-updates.yml`, `deploy/updates/`, Anleitung und Ergebnisnachweis.
**Interfaces:** Consumes CI-Artefakte und getrennt eingerichtete Onlinekeys; publishes immutable private prerelease; systemd-User-Timer invokes Task 2.

- [x] Gemeinsamen Programmsatz für fünf Plattformen bauen, signierten Feed erzeugen und lokale Prüfung ausführen; Workflow mit actionlint prüfen.
- [x] Main-only CI-/Signier-/Releasepfad und explizite native User-Timervorlage anbinden. Keine ungeprüfte Produktinstallation.
- [x] make check/dist, govulncheck und realen PR-CI-Lauf prüfen; einmal frischer unabhängiger Branchreview, wichtige Befunde mit Regression beheben.
- [x] PR anlegen/anhängen, tatsächlichen Aktivierungsstand und verbleibende Betriebsfreigaben dokumentieren. Onlinekeys nach expliziter Freigabe eingerichtet, PRs integriert, Main-Publisher und echter privater GitHub-Download mit nativer Aktivierung geprüft. Rocky-Sandbox mit Ersatzkommando geprüft; echter Rocky-Timer und Produktupdates noch nicht freigegeben. [Nachweise](../../development/2026-10-25-development-updates.md).
