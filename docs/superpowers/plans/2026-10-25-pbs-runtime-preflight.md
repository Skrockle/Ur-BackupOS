# PBS runtime preflight Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Vor dem PBS-Paketbau nachweisen, ob der gewählte systemd-PID1-Userspace auf dem isolierten Rocky-Testhost mit aktiven Schutzgrenzen startet.

**Architecture:** Ausschließlich rootless Podman unter `backupdev` auf `ur-backupos-dev` / 192.168.1.173. Ein offizielles Debian-13-Basisimage wird per Digest fixiert, mit nativen signaturgeprüften Debian-systemd-Paketen ergänzt und ohne Portfreigabe oder Hostdatenmount getestet. Noch keine PBS-Konfiguration, Datastores oder Produktdienste.

**Tech Stack:** Rocky 10.2, Podman 5.8.2, cgroup v2/systemd, SELinux enforcing; Debian 13 amd64; offizielle native Pakete.

**Spec:** [Gesamtkonzept §8](../specs/2026-10-25-ur-backupos-technical-concept.md), A12; SEC-001/003/006/008/018/020/021, REQ-OPS-004 und REQ-PERF-002 teilweise. Dieser Vorlauf qualifiziert keine Backups oder Ressourcenbudgets.

## Global Constraints

- Ausschließlich Benutzercontainer/-images im bereitgestellten Laborhost, synthetischer Testkontext. Keine vdb–vdi-Geräte, Formatierung, USB-/Cloud-/Produktionsdaten.
- Kein `--privileged`, kein Host-/dev-/Socketmount, kein Hostnetz/PIDnamespace, kein Abschalten von SELinux oder Seccomp.
- Keine globale SELinux-Booleanänderung als beiläufiger Fix. Cgroup-/SELinux-Fehler müssen mit Nachweisen geklärt werden; falls dafür Host-root benötigt wird, nur den konkreten fehlenden Zugang anfordern.
- Laufzeit zunächst netzlos; rootless Builder benötigt ausschließlich Debian-Paketdownload. Keine private Konfiguration oder Schlüssel im Buildkontext.
- Testcontainer eindeutig benennen, nur eigene Ressourcen entfernen. Bestehende Images/Container nicht pauschal bereinigen.
- Imagevertrauen dieses Labors: offizielles Docker-Library-Repository über TLS und festgehaltener Digest, Debian-APT-Signaturprüfung. Keine eigene Publisher-Signaturqualifikation oder Produktionsfreigabe behaupten.

## Review Focus

- Ressourcenlimits müssen im tatsächlichen Container-cgroup bestätigt werden, Flags allein genügen nicht.
- Systemd darf keine Host-cgroup-/Geräteverwaltung erhalten.
- Schreibbare Runtimeverzeichnisse sind eigene tmpfs, keine Hostdaten.
- Fehlender Boot/Shutdown ist ein negatives Ergebnis und kein Anlass für pauschale Rechteausweitung.
- Ein minimaler systemd-Start ersetzt noch keinen PBS-, Datastore-, Backup-/Restore- oder Leerlaufnachweis.

## Task 1: Fixierte Ausgangslage und Paketversionen

**Files:** Fortschrittsnachweis `docs/development/2026-10-25-pbs-runtime-preflight.md`; später `deploy/pbs/lab/Containerfile.systemd`.
**Interfaces:** Exaktes Image und Paketversionen für Task 2.

- [x] Bestehende VM und rootless Laufzeit lesend prüfen: 4 vCPU, rund 7,5 GiB RAM, 18 GiB freies /home; `container_manage_cgroup=off`, Seccomp/SELinux aktiv.
- [x] Offizielles Basisimage laden und fixieren: `docker.io/library/debian@sha256:4876fdea29cac1a33a3195f1eb1952feb1fca7dd6dd00be3e2f1879cf20d34d2`, Image-ID `133aec7ab1411181567fef7fc3f4512123e1f9660090b49851de4b698b4ff772`.
- [x] In eindeutigem temporärem Benutzercontainer Debian-Paketmetadaten mit aktiver APT-Signaturprüfung lesen; systemd/systemd-sysv 257.13-1~deb13u1, ca-certificates 20250419+deb13u1 und tatsächlich wirksame Limits protokolliert.

## Task 2: Konfinierter PID1-/Shutdownversuch

**Files:** Versionierter Labor-Containerfile und Fortschrittsnachweis.
**Interfaces:** Consumes Task 1 pin; produces tatsächliches Laufzeitergebnis oder konkreten Blocker.

- [x] Nur die systemd-Testbasis gebaut; vollständige Paketliste im Probeimage erfasst. Native Pakete unverändert.
- [x] Mit begrenzten rootless Standardcapabilities, NoNewPrivileges, Seccomp, privaten Namespaces, read-only Root und begrenzten Runtime-tmpfs gestartet. Keine zusätzliche Capability oder Policyänderung.
- [x] Bootzustand running, keine fehlgeschlagene Unit, eigenes Containerlabel, tatsächliche cgroup-Limits, UID-Mapping, Schreibablehnung auf Root und Shutdown mit Exitcode 0 geprüft. Kein vollständiger Namespace-Hostvergleich behauptet.
- [x] Linger gezielt für backupdev nach Nutzer-Passworteingabe in der vorbereiteten noVNC-Konsole aktiviert und per SSH bestätigt. Derselbe Container überlebt das Ende der startenden Verbindung und läuft 32 Sekunden später in getrennter SSH-Prüfung ohne fehlgeschlagene Unit. Keine allgemeine sudo-Freigabe.
- [x] Sitzungsproblem und anfängliches Bus-Readinessrennen ohne Schutzabschwächung geklärt. Der anschließende PBS-Serverbau-/Datastoreteilplan ist getrennt zu konkretisieren.
- [x] Eigene Testcontainer gestoppt/entfernt, keine globale Enginebereinigung. Resultat und verbleibende Sicherheits-/Freigabegrenzen dokumentiert.
