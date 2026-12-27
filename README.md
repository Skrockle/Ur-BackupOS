# Ur-BackupOS

Backup-Appliance auf Rocky Linux, geschrieben in Go. Geplant sind ein gemeinsamer Server mit Weboberfläche, Agenten für die gesicherten Rechner, verschlüsselte und deduplizierte Sicherungen mit restic und ein lokaler Primärspeicher auf RustFS. Dazu kommen später eigenständige USB- und S3-Archive.

**Status (5. Dezember 2026): Version 1 ist nicht releasereif.** Es gibt eine Entwicklungsversion, die auf Testsystemen läuft. Eine freigegebene Produktionsversion gibt es nicht. Was noch fehlt, steht in der [Roadmap (#30)](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/30) und unten unter „Offen“.

[Repository](https://git.gozdzik.online/Justus/Ur-BackupOS) · [Roadmap #30](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/30) · [Mitarbeit und Releaseablauf](CONTRIBUTING.md) · [Sicherheit melden](SECURITY.md)

![Ur-BackupOS: grafische Übersicht der eigenen Programme, externen Komponenten, Datenwege und des Entwicklungsstands](docs/architecture/program-overview.svg)

[Grafische Programmübersicht: Was läuft wo, eigene Programme und externe Komponenten](docs/architecture/program-overview.md)

## Was es heute gibt

Die Angaben sind Entwicklungs- und Laborstand. Jede Seite unter `docs/` nennt, bis zu welcher Stufe etwas nachgewiesen ist. Ein Modelltest, ein Test im Labor und eine Betriebsfreigabe sind getrennt, und keine davon ersetzt die nächste.

- **Server** (`cmd/urbackupos-server`): SQLite-Zustand (aktuell Schema 19) mit dauerhaften Aufträgen, Sperren, Wiederanlauf und Zeitplänen, Rollen und Zertifikatsidentitäten per mTLS, Vault mit Schlüsselrotation, unabhängiger Auditdienst, Retention und Restoresteuerung. [Servergrundlage](docs/development/2026-10-26-server-foundation.md), [Zustandsbasis](docs/development/2026-10-26-sqlite-state.md), [Zugriffskontrolle](docs/development/2026-10-27-access-control.md), [Vault](docs/development/2026-10-27-vault.md).
- **Sicherung und Restore:** Der native restic-Pfad (gepinnt auf 0.20.0, Pläne aus 0.19.1 laufen weiter) sichert verschlüsselt, dedupliziert und komprimiert und stellt isoliert wieder her. Er läuft im Labor auf Rocky Linux. [Nachweis](docs/development/2026-10-30-native-runner.md), [Release-1-Stand](docs/development/2026-10-29-release1-status.md) (Zwischenstand, historisch).
- **Linux-Agent** (`cmd/urbackupos-agent`, Roadmap #52): Der Agent holt Aufträge per mTLS ab, führt sie aus und meldet den Abschluss. Der Server bestätigt den Abschluss unabhängig. Dazu gehören Dienstbetrieb, Wiederanlauf nach Neustart und der Produkt-Restore eines Agentenpunkts. [Agentenleitfaden](docs/development/agent-guide.md), [Agentenlauf](docs/development/2026-11-03-agent-run.md), [Produkt-Restore](docs/development/2026-12-03-agent-point-product-restore.md).
- **Speicher:** Primärspeicher ist RustFS (S3) mit Erasure Coding EC:2 über acht Datenplatten, je Platte LUKS2 und XFS ([Entscheidung](docs/architecture/2026-11-14-rustfs-primary-storage.md), vorläufig). Das Werkzeug `urbackupos-storage` richtet Platten ein und ersetzt sie; es ist ein eigener schmaler Helfer mit Root-Rechten, der Server selbst bleibt unprivilegiert. [Teilplan Einrichtung und Ersatz](docs/architecture/2026-12-04-storage-provisioning.md).
- **Appliance-Image** (Roadmap #72/#73): `scripts/image/build-image.sh` baut aus dem gesperrten Rocky-10.3-Paketsatz ein GPT-Image mit EFI, Slot A, Slot B und Dienstepartition. Es startet im Labor unter UEFI und mit Secure Boot, läuft mit SELinux im Enforcing-Modus, hat gesperrten Root-Zugang und eine nftables-Firewall. Für A/B-Updates mit Rollback gibt es die Zustandsmaschine `internal/slotswitch`; die Anbindung an Bootloader und Image ist noch nicht bewiesen. [Image-Bau und Bootnachweis](docs/architecture/2026-12-05-image-build-test.md), [A/B-Update und Rollback](docs/architecture/2026-12-05-ab-update-rollback.md), [Paketsatz](docs/architecture/2026-11-30-appliance-bundle-manifest.md).
- **Weboberfläche** (Roadmap #54, in Arbeit): Go-Templates mit eingebettetem HTML und CSS, Deutsch und Englisch, Farbthemen, Anmeldung per Clientzertifikat. Vorhanden sind eine Rechnertabelle mit Rechner-Detailseite, Systemleistung aus dem lokalen `node_exporter` (Verlauf der letzten 60 Minuten im Arbeitsspeicher), auf der Übersicht ein 14-Tage-Verlauf der bestätigten Backups, ein Speicherpool-Dashboard für RustFS, eine Firewall-Seite mit privilegiertem Helfer, eine Einrichtungsliste und ein Pool-Assistent, der bisher nur erkennt und plant. [Bedienung](docs/development/2026-10-28-localized-console.md), [Systemleistung](docs/development/2026-12-05-host-metrics-console.md), [Pool-Assistent](docs/development/2026-12-05-pool-wizard-planning.md), [Firewall-Helfer](docs/architecture/2026-12-05-firewall-helper.md).
- **Monitoring:** Prometheus-Metriken und ein mTLS-Node-Exporter. [Vertrag](docs/development/monitoring-contract.md), [Architektur](docs/architecture/2026-10-25-prometheus-monitoring.md), [Labor-Konfiguration](deploy/monitoring/lab/README.md).
- **Energieplanung:** Eine lesende Vorschau für Suspend und geordnetes Ausschalten. Die Ausführung auf dem Host fehlt. [Energieplaner](docs/development/2026-10-28-energy-planning.md).
- **Entwicklungsupdates:** Ein signierter Entwicklungskanal (Releases `dev-N` auf Gitea, TUF-Prüfung durch `urbackupos-update`). Produktive Updates sind damit nicht freigegeben. [Einrichtung und Stand](docs/development/2026-10-25-development-updates.md).

Weitere Programme im Repository: `urbackupos-check` (Modellprüfungen, siehe unten), `urbackupos-witness` (Auditdienst), `urbackupos-firewall` (Firewall-Helfer), `urbackupos-source-exec`, `urbackupos-release`.

## Offen

Diese Punkte sind nicht abgenommen. Maßgeblich ist die [Roadmap #30](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/30).

- Das Image ist nur als Testimage mit Labornachweis belegt (#72). Die A/B-Anbindung an den Bootloader (#73), Installation und sichere Produktupdates (#64) fehlen noch.
- Der durchgängige Restore auf dem Produktpfad und der Datenpool (#59): Der Pool-Assistent kann noch keine Platten einrichten, das Ausführen folgt als Teil 2. Das Verhalten bei Stromausfall und zwei ausgefallenen Platten (#74) ist im Labor geprüft, die physische Abnahme steht aus.
- Die Weboberfläche deckt noch nicht alle Bedienabläufe ab (#54).
- Der Windows-Client mit VSS (#53), die QNAP-App für QTS und QuTS hero (#55), das Unraid-Plugin (#56), Docker- und Datenbanksicherung (#57/#58), rotierende USB-Archive (#60) und das S3-Archiv (#61) sind noch nicht umgesetzt.
- Fachmetriken und Alarme (#62), Netzwerkverwaltung, Stromsparbetrieb und Leistungsmessung (#63), Schlüsselrettung und Wiederaufbau der Appliance (#65) und die Gesamtabnahme mit Restorematrix, Ausfalltests und Sicherheitsreview (#66).
- Nach v1: macOS-Client (#67) und Proxmox als reiner Clientteil (#68). Ein PBS-Server, PBS-Container oder eine Rocky-Portierung gehören nicht zum Plan.

## Sprache, Sicherheit, Nachweise

Go ist verbindlich für alle eigenen Dienste, Agenten, Helfer und Wartungswerkzeuge. Die Weboberfläche kommt ohne JavaScript-Framework aus; kleines JavaScript bleibt auf Browserinteraktion begrenzt. Fremdengines (restic, RustFS) werden unverändert eingebunden. [Sprachentscheidung](docs/architecture/2026-10-25-language-policy.md), [AGENTS.md](AGENTS.md).

Jede Architekturentscheidung bewertet vorab die Folgen für Sicherheit und Restore. Anforderungen tragen stabile `REQ-*`- und `SEC-*`-IDs. Offene Sicherheitsfragen blockieren die betroffene Freigabe. [Softwareanforderungen](docs/requirements/software-requirements.md), [Sicherheitsanforderungen](docs/security/security-requirements.md), [Vorlage für Architekturentscheidungen](docs/architecture/decision-template.md).

## Bauen und prüfen

Voraussetzung ist die Go-Version aus [.go-version](.go-version) (derzeit 1.27.4).

```sh
make check      # Formatierung, vet und Tests mit Race Detector
make ci-local   # alles, was früher die GitHub-CI lief (auch Windows-/macOS-Cross-Builds)
make fuzz
make dist
make server     # baut .build/urbackupos-server
```

Der Entwicklungsserver bietet geschützte, lesende Status- und Metrikendpunkte; `/readyz` bleibt HTTP 503, bis echte Backupbereitschaft nachgewiesen ist. Die [Beispielkonfiguration](deploy/server/server.example.json) ist absichtlich ungültig. Mit eingeschränkten Schreibrechten lassen sich die Go-Caches ins Projekt legen:

```sh
export GOCACHE="$PWD/.cache/go-build" GOMODCACHE="$PWD/.cache/go-mod" GOTOOLCHAIN=local
```

Das Modellprüfwerkzeug liest nur explizite JSON-Dateien und führt keine Backups, Formatierungen oder Netzwerkzugriffe aus. Exitcode 0 heißt gültige Modellprüfung, 1 fachlicher oder Dateifehler, 2 falsche Benutzung.

```sh
.build/urbackupos-check storage-plan testdata/storage-mixed.json
.build/urbackupos-check archive-closure testdata/archive-chain.json
.build/urbackupos-check client-check testdata/client-macos-pending.json   # wird absichtlich mit Exitcode 1 abgewiesen
```

Die Ergebnisse sind Modellrechnungen und keine Hardware-, Kapazitäts- oder Clientfreigabe.

## CI und Entwicklungsweg

Die CI läuft auf Gitea mit dem eigenen Runner (Fast CI auf Push und Pull Request, Full CI und Dev-Release nach Zeitplan bzw. manuell). Geprüft wird vor dem Merge zusätzlich mit `make ci-local` auf der Build-VM. [Aufbau der CI](docs/development/ci-cd-architecture.md) (enthält noch Abschnitte aus der GitHub-Phase).

Das führende Repository ist seit dem 6. Dezember 2026 wieder [Justus/Ur-BackupOS auf Gitea](https://git.gozdzik.online/Justus/Ur-BackupOS). GitHub (`Skrockle/Ur-BackupOS`) ist ein reiner Push-Spiegel ohne CI. Ältere Dokumente nennen Gitea-Nummern, alte GitHub-Archivnummern oder die GitHub-Nummern #51–#98 aus der Phase vom 3. bis 6. Dezember. Die Zuordnung steht in [docs/development/2026-12-03-github-issue-mapping.md](docs/development/2026-12-03-github-issue-mapping.md) (Gitea → GitHub); die Gitea-Nummer ist maßgeblich.

## Weiterführende Dokumente

- [Technisches Gesamtkonzept](docs/superpowers/specs/2026-10-25-ur-backupos-technical-concept.md) und [Umsetzungsfolge](docs/superpowers/plans/2026-10-25-implementation-roadmap.md)
- [Arbeitsregeln für KI-Agenten](AGENTS.md) und [ausführlicher Agentenleitfaden](docs/development/agent-guide.md)
- [QNAP-NAS als Sicherungsquellen](docs/architecture/2026-10-26-qnap-sources.md): verbindlicher v1-Umfang, Implementierung und reale Qualifikation stehen aus
- [Rocky-Testumgebung](docs/development/2026-10-25-rocky-test-environment.md) und [RustFS-Achtplatten-Set mit Kaltstart-, Heal- und Stromausfallnachweisen](docs/development/2026-11-14-rustfs-8disk-set.md)
- [Native Netzwerk- und Serveranbindung](docs/development/2026-10-30-managed-native-server.md) und [Agentenabruf und Statusannahme](docs/development/2026-10-30-agent-work-endpoints.md)
- [Optionale private Listen-Adresse](docs/development/2026-12-05-private-listen.md) und [Test-Passwortanmeldung](docs/development/2026-12-05-test-password-login.md), beide nur für Laborinstanzen
