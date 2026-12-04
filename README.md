# Ur-BackupOS

Rocky-basierte Backup-Appliance mit gemeinsamer Oberfläche, Verschlüsselung, Deduplizierung, Kompression und eigenständigen USB-/S3-Archiven. Der aktuelle Stand enthält das technische Konzept, Go-Sicherheitsmodelle, Entwicklungsupdates und einen ausführbaren mTLS-Entwicklungsserver; eine installierbare oder produktionsreife Backup-Appliance liegt noch nicht vor.

[Repository](https://github.com/Skrockle/Ur-BackupOS) · [CI](https://github.com/Skrockle/Ur-BackupOS/actions) · [Mitarbeit und Releaseablauf](CONTRIBUTING.md) · [Sicherheit melden](SECURITY.md)

**[Grafische Programmübersicht: Was läuft wo, eigene Programme und externe Komponenten](docs/architecture/program-overview.md)**

![Ur-BackupOS: grafische Übersicht der eigenen Programme, externen Komponenten, Datenwege und des Entwicklungsstands](docs/architecture/program-overview.svg)

- [Technisches Gesamtkonzept](docs/superpowers/specs/2026-10-25-ur-backupos-technical-concept.md)
- [Umsetzungsfolge](docs/superpowers/plans/2026-10-25-implementation-roadmap.md)
- [M0a-Teilplan](docs/superpowers/plans/2026-10-25-m0a-safety-models.md)
- [Ausführungsstand](docs/superpowers/plans/2026-10-25-m0a-progress.md)
- [Verbindliche Sprach- und Wartungsentscheidung](docs/architecture/2026-10-25-language-policy.md)
- [Arbeitsregeln für KI-Agenten](AGENTS.md) und [ausführlicher Agentenleitfaden](docs/development/agent-guide.md)
- [Softwareanforderungen mit Abnahmekriterien](docs/requirements/software-requirements.md)
- [QNAP-NAS als Sicherungsquellen: Umfang und Sicherheitsentscheidung](docs/architecture/2026-10-26-qnap-sources.md) und [Qualifikationsplan](docs/superpowers/plans/2026-10-26-qnap-source-qualification.md)
- [Sicherheitsanforderungen](docs/security/security-requirements.md)
- [Vorlage für Architekturentscheidungen mit Sicherheitsprüfung](docs/architecture/decision-template.md)
- [Prometheus-/Node-Exporter-Architektur](docs/architecture/2026-10-25-prometheus-monitoring.md) und [nächster Go-Metrikteilplan](docs/superpowers/plans/2026-10-25-m0mon-a-metrics-contract.md)
- [Rocky-Testbootstrap](docs/superpowers/plans/2026-10-25-m0b-bootstrap-progress.md) und [versionierte Labor-Monitoringkonfiguration](deploy/monitoring/lab/README.md)

## Gemeinsame Programmiersprache

Go ist verbindlich für alle eigenen Dienste, Agenten einschließlich späterer Mac-Clients, Adapter, Helper und Wartungswerkzeuge. Die gemeinsame Weboberfläche wird mit Go-Templates und eingebetteten HTML-/CSS-Dateien ausgeliefert; kleines JavaScript bleibt auf Browserinteraktion begrenzt. Die bisherige React-/TypeScript-Planung entfällt. Plattforminstaller bleiben dünne Integrationen; Fremdengines werden unverändert eingebunden. [AGENTS.md](AGENTS.md) verankert diese Regeln für weitere Änderungen.

## Sicherheit und Nachweise

Jede Architekturentscheidung bewertet Sicherheits- und Restorefolgen vor ihrer Umsetzung. Anforderungen tragen stabile `REQ-*`-/`SEC-*`-IDs; Teilpläne und Prüfberichte nennen die tatsächlich nachgewiesene Stufe. Modelltest, echter Backendtest und Betriebsfreigabe sind getrennt. Eine Änderung mit wesentlicher offener Sicherheitsfrage erhält keine betroffene Produktionsfreigabe. Neben den M0a-Modellen sind inzwischen begrenzte M0b-Bootstrap-/Monitoringprüfungen nachgewiesen; eine installierbare Backup-Appliance oder Produktionsfreigabe liegt weiterhin nicht vor.

## Lokale Prüfung

Der [native Entwicklungsserver](docs/development/2026-10-26-server-foundation.md) lässt sich mit `make server` oder direkt mit `go build -o .build/urbackupos-server ./cmd/urbackupos-server` bauen. Er bietet geschützte read-only Status-/Metrikendpunkte auf Loopback. `/readyz` bleibt HTTP 503, bis echte Backupbereitschaft implementiert und nachgewiesen ist. Konfiguration: [absichtlich ungültiges Beispiel](deploy/server/server.example.json). Die signierte Update-Komponentenliste wird dadurch nicht automatisch erweitert.

Die [SQLite-Zustandsbasis aus AP01/#11](docs/development/2026-10-26-sqlite-state.md) persistiert Quellen-/Ziel-/Policy-/Jobmetadaten mit WAL/FULL, Schema-/Fremdschlüsselprüfung und exklusivem Controllerlock. [AP02/#12](docs/development/2026-10-27-persistent-jobs.md) ergänzt dauerhafte Jobs, Ressourcenlocks, Wiederanlauf, begrenzte interne Worker und tägliche Zeitpläne. Vorhandene Schemata werden ausschließlich mit `state-migrate` nach geprüfter Vorherkopie auf das aktuelle Schema 17 gehoben. [Dauerhafte Ausführungsadmission](docs/development/2026-10-30-durable-start-window.md) bewahrt die zugelassene Startfrist; unbekannte historische Fristen erlauben nur Abgleich. Der Server meldet Zustandssummen; native Backends und verschlüsseltes Recoverybundle folgen gesondert. [Arbeitspakete (Gitea; historisch GitHub #37)](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/30) sind der verbindliche Entwicklungseinstieg.

Die [Rollen-/Objektgrenzen und der interne Sitzungsvertrag](docs/development/2026-10-27-access-control.md) werden durch [persistente Zertifikatsbindungen](docs/development/2026-10-27-managed-identities.md) ergänzt: Schema 3, einmalige gepinnte Einladungen, native Aufnahme/Rotation, Laufzeitwiderruf und begrenztes bereinigtes Audit. Der Verwaltungsmodus ist ausdrücklich optional. [Offline-Client-CA, lokale CSRs und verschlüsselte Schlüsseldateien](docs/development/2026-10-27-offline-pki.md) ergänzen jetzt den Provisionierungsweg. Der [versionierte Vault mit Hauptschlüsselrotation, Jobübergabe und unabhängigem Recoveryexport](docs/development/2026-10-27-vault.md) ist ebenfalls angebunden. [Browseradministration und verpflichtendes Offline-Ausstelleraudit](docs/development/2026-10-28-browser-and-issuer-audit.md) ergänzen Schema 6: Anmeldung/CSRF, scoped Metadaten/Audit und bestätigter laufender Widerruf mit echten Browsernachweisen. Tatsächliche unabhängige Hosttrennung, Infrastrukturzertifikatsbetrieb und vollständige Backend-Recoveryfreigabe bleiben offen. [Unabhängiger Go-Auditdienst und kontrollierte lesende Recoveryadministration](docs/development/2026-10-27-audit-witness.md) ergänzen Schema 5; bestätigte Auditrotation ist implementiert, eine Backendfreigabe wird dadurch nicht erteilt.

Das Modul benötigt Go 1.27.4; die gemeinsame Build-/CI-Werkzeugkette ist in [.go-version](.go-version) festgelegt. Die Sicherheitsmodelle nutzen die Standardbibliothek; das interne Monitoringpaket verwendet die festgelegte offizielle Prometheus-Go-Clientbibliothek samt `go.sum`. Mit dieser Werkzeugkette auf dem PATH:

```sh
make check
make fuzz
make dist
```

CI läuft seit dem 3. Dezember 2026 auf GitHub Actions mit GitHub-gehosteten Runnern (`ubuntu-latest`, `windows-latest`) und testet nativ auf Linux und Windows, einschließlich Race Detector, Browserprobe, Formatierung, Vet, Parser-Fuzzing, Workflow-Lint und `govulncheck`. Reine Doku-Änderungen (`docs/**`, `*.md`) lösen keinen CI-Lauf aus; die tägliche Full CI hält den signierten Entwicklungskanal aktiv. macOS bleibt pausiert (reale Clientqualifikation folgt mit den jeweiligen Clientpaketen). Builds decken Linux amd64/arm64, macOS Intel/Apple Silicon und Windows amd64 ab. Der manuelle Draft-Prereleasepfad bleibt erhalten. [Aufteilung, Trigger und Kostenregeln der CI](docs/development/ci-cd-architecture.md). Zusätzlich gibt es einen signierten nativen Entwicklungskanal: Nach grüner main-CI veröffentlicht GitHub einen gemeinsamen Programmsatz als Release `dev-N`; der ausdrücklich aktivierte Go-Updater prüft TUF-Vertrauen und Buildidentität vor dem atomaren lokalen Wechsel. [Einrichtung, Rückfall und tatsächlicher Aktivierungsstand](docs/development/2026-10-25-development-updates.md). Produktive Backup-/Backend-/Schemaupdates sind dadurch nicht freigegeben.

Bei eingeschränkten Schreibrechten können Go-Caches lokal im Projekt liegen:

```sh
export GOCACHE="$PWD/.cache/go-build"
export GOMODCACHE="$PWD/.cache/go-mod"
export GOTOOLCHAIN=local
go test ./...
go vet ./...
mkdir -p .build
go build -o .build/urbackupos-check ./cmd/urbackupos-check
```

Das Prüfwerkzeug liest ausschließlich explizite reguläre JSON-Dateien bis 1 MiB und schreibt Ergebnisse auf stdout. Es enthält keine Datenträgerformatierung, Dienstinstallation, Netzwerkverbindung oder Backupausführung.

Die Kapazitätsvorschau akzeptiert höchstens 128 physische Laufwerke mit Identitäten bis 256 Byte. JSON-Feldnamen verwenden exakt `lower_snake_case`; doppelte Felder und Verschachtelung über 64 Ebenen werden abgewiesen. Diese Grenzen verhindern übergroße oder mehrdeutige Vorschauen und sind keine allgemeine Hardwarefreigabe.

```sh
.build/urbackupos-check storage-plan testdata/storage-mixed.json
.build/urbackupos-check archive-closure testdata/archive-chain.json
.build/urbackupos-check client-check testdata/client-macos-pending.json
```

Das Speicherbeispiel enthält 40 TiB bereits bereinigte nutzbare Laufwerksbereiche: zwei RAID6-Gruppen ergeben 24 TiB Datenkapazität und 16 TiB Parität vor Dateisystem-/Poolreserve. Das Modell ersetzt keine Hardwareinventarisierung, Alignmentprüfung oder Kapazitätsfreigabe. Physische IDs stammen im späteren Produkt aus einem qualifizierten Inventaradapter; frei eingegebene IDs sind kein Nachweis realer Geräteidentität.

Das Archivbeispiel muss `db-base`, `db-wal-001`, `db-wal-002` und `db-target` in dieser Reihenfolge liefern. Eine berechnete Abhängigkeitshülle beweist nicht die Existenz oder Integrität echter Backupdaten.

Das Mac-Beispiel wird absichtlich mit Exitcode 1 abgewiesen: Der Agentbericht allein verleiht keine serverseitige Clientfreigabe. Die CLI kann eine hypothetische Qualifikation aus einer lokalen Datei prüfen; sie ist kein Registrierungsdienst und keine Sicherheitsgrenze gegenüber manipulierten Eingabedateien. Exitcode 0 bedeutet nur eine gültige Modellprüfung, 1 einen fachlichen/Datei-/Ausgabefehler und 2 falsche Benutzung.

## Interner Zustands- und Metrikbaustein

`internal/monitoring` validiert begrenzte unveränderliche Snapshots für lokale Backups, USB-/S3-Archive und isolierte Restoretests. Ungültige Updates verwerfen die Fachwerte; Scrapes erneuern keine Erfassungszeit. Ein interner read-only Handler erzeugt 13 Metrikfamilien über eine eigene Prometheus-Registry, ohne Listener, Jobausführung oder Datenbankzugriff. [Vertrag, Grenzen und Integration](docs/development/monitoring-contract.md), [Umsetzungsnachweis](docs/superpowers/plans/2026-10-25-m0mon-a-progress.md). Keine echte Backup-/TLS-/Restorefreigabe aus den Pakettests ableiten.

## Clientplattformen

Die Modelle berücksichtigen Linux/Windows amd64 sowie macOS auf Apple Silicon (`darwin/arm64`) und Intel (`darwin/amd64`). macOS ist eine verbindliche spätere Clientplattform. Native Dienstintegration, Full Disk Access, APFS-Konsistenz, Metadaten und Restore müssen dafür gesondert implementiert und getestet werden. Cross-Compilation allein ist keine Clientfreigabe.

## Nächste technische Nachweise

QNAP-NAS mit QTS und QuTS hero gehören seit dem 26. Oktober 2026 verbindlich zum Quellumfang (REQ-QNAP-001–003). Geplant sind Freigabensicherung, qualifizierte Konsistenz-/Metadatenprofile und isolierter Restore einschließlich unabhängiger USB-/S3-Kopien. Implementierung und reale QNAP-Backup-/Restorequalifikation stehen aus; konkrete Modelle/Firmware werden vor deren Tests aufgenommen.

v1 entwickelt den nativen Ur-BackupOS-Server mit restic für Dateien und Archive, einschließlich geplanter QNAP-App; der lokale Primärspeicher wird nach der [RustFS-Entscheidung](docs/architecture/2026-11-14-rustfs-primary-storage.md) (14.11.2026, vorläufig) über S3 angebunden und ersetzt rest-server als Primärziel. Proxmox kommt erst nach v1 und ausschließlich als Clientteil. PBS-Server, Container oder Rocky-Portierung gehören nicht zum Produktplan. [Servergrundlage](docs/superpowers/plans/2026-10-26-server-foundation.md) und SQLite sind vorhanden; die [persistente Jobsteuerung](docs/superpowers/plans/2026-10-26-persistent-jobs.md) ist auf ihrer Orchestrierungsstufe abgenommen. Aktuell folgen Identitäten/Rollen/Secrets und der reale restic-Backup-/Restorepfad. Vollständige Leerlaufmessung und weitere Quelladapter bleiben offen. Die [Rocky-Testumgebung](docs/development/2026-10-25-rocky-test-environment.md) und der unprivilegierte mTLS-Node-Exporter sind davon getrennte Entwicklungsnachweise.

## Optionale Betriebsintegration

Eine konkrete externe Prometheus-/Unraid-Konfiguration ist ein standortbezogenes Extra. Sie gehört nicht zur Produktinstallation oder zum CI-/Releasepfad. Lokale Sonderkonfigurationen unter `deploy/monitoring/unraid/` werden nicht versioniert; private Schlüssel verbleiben außerhalb des Repositorys. Die Nutzerkonfiguration wurde laut Rückmeldung im aktiven Prometheus-Config-Verzeichnis abgelegt und umbenannt; ein erfolgreicher Scrape ist damit noch nicht nachgewiesen. Generische Exporter-/Monitoringverträge werden unabhängig davon weiterentwickelt.

## Stromsparbetrieb

Zeitplanabhängiger Suspend und geordnetes Ausschalten sind verbindlicher v1-Umfang. Der [erste gemeinsame Energieplaner](docs/development/2026-10-28-energy-planning.md) berücksichtigt tatsächliche Zustände und liefert eine lesende Vorschau; noch keine Hostausführung. Reale Wake-/Entsperr-/Poolqualifikation und W/Wh-Messung bleiben erforderlich. Die Entwicklungs-VM wird nicht abgeschaltet.

Das führende Repository ist seit dem 3. Dezember 2026 [Skrockle/Ur-BackupOS auf GitHub](https://github.com/Skrockle/Ur-BackupOS) (öffentlich). Gitea (`git.gozdzik.online`) ist abgelöst; ältere Dokumente verweisen noch auf Gitea- oder alte GitHub-Issuenummern, die [Issue-Zuordnung](docs/development/2026-12-03-github-issue-mapping.md) übersetzt sie. Die versionierten Vorschauen liegen außerdem direkt unter `docs/development/images/` im lokalen Checkout.

### Betriebsoberfläche und Sprachen

Die bestehende Go-Webadministration bietet Deutsch/Englisch und Dark/Light/System. [Bedienung, English operator guide, echte Screenshots und Prüfgrenzen](docs/development/2026-10-28-localized-console.md). Die Übersicht trennt Auftragszustand, Speicher, Energie und Auditnachweise; fehlende Messungen bleiben unbekannt. Kein produktiver Backup-/Restore- oder Sleep-/Wake-Nachweis durch die UI.

Der [aktuelle Backup-Arbeitsbereich](docs/development/2026-10-28-backup-workspace.md) ergänzt echte persistente Registrierung von Quellen, Sicherungszielen und täglichen Backupplänen, Inventare/Details und Auftragsfilter. Schema 7 bestätigt Konfiguration und Audit atomar; bestehende Zustände benötigen eine ausdrückliche Migration. Metadatenanlage startet keine Sicherung und ersetzt keine Agent-/Backend-/Restoreanbindung.

[Lastabhängige Jobpools](docs/development/2026-10-29-job-pools.md) bündeln bis zu 32 Backuppläne in einem täglichen Startfenster. CPU-/RAM-/I/O-Druck-/Netzgrenzen, Parallelitätslimit und Startabstand steuern neue Starts. Deutsch/Englisch, Poolanlage/-inventar/-details und Energieprojektion sind integriert. Verpasste Fenster bleiben Rückstand; automatische Hostübergänge und gemessene Energieeinsparung sind noch nicht freigegeben.

Der [aktuelle v1-Stand mit offenen Releasegates und getrennten VM-Nachweisen](docs/development/2026-10-29-release1-status.md) benennt die noch fehlende Produktkette. Ein echter nativer restic-Backup-/Restorevorlauf auf Rocky10 ist belegt; der SSH-Zugang zur separaten Labor-VM 192.168.1.173 ist wiederhergestellt (14.11.2026) und die VM trägt das 8er-RustFS-Set mit [Kaltstart-/Heal-/Stromausfallnachweisen](docs/development/2026-11-14-rustfs-8disk-set.md).

Der [gemeinsame native Runnerpfad](docs/development/2026-10-30-native-runner.md) verbindet jetzt das lokale Linux/amd64-Entwicklungsprofil mit Store/Vault, erneuerbaren Claims und geschützten nativen Abschlussbelegen. Echte Backup-/Restore- und Wiederanlaufproben sind lokal auch unter dem Race-Detector bestanden. Noch keine produktive Serverregistrierung, öffentliche Restorebedienung oder Netzwerk-/Append-only-Freigabe.

Der [isolierte native Netzwerkpfad und die aktualisierten Enginebuilds](docs/development/2026-10-30-rest-gateway.md) ergänzen echte mTLS-/Append-only-/Quoten-/Restoreproben. [Lieferprofile](deploy/backends/README.md) fixieren Herstellerquellen, Modulstände und reproduzierte Binärdigests. Der Anschluss dieses Pfades an produktive Serveridentität/Agentjobs bleibt offen.

Der [kontrollierte native Empfangsprozess](docs/development/2026-10-30-native-receiver.md) setzt das geprüfte Append-only-/Quotenprofil selbst und teilt Prozess-/Deskriptorlogik mit restic. Die echte Netzprobe läuft durch diesen Owner; der dauerhafte Server-/Jobanschluss bleibt offen.

Der [interne native Serveranschluss](docs/development/2026-10-30-managed-native-server.md) verbindet den kontrollierten Receiver mit der bestehenden dauerhaften mTLS-Agentenaufnahme und dem aktuellen Widerruf. Echte Sicherung/Restore und Serviceausfall sind geprüft; öffentliche Aktivierung und Agentauftrag-/Secret-/Commitfluss bleiben offen. Die Dedup-Probe unterscheidet jetzt native Dateidatenblöcke und Verzeichnismetadaten.

[Gebundener Agentenabruf und Statusannahme](docs/development/2026-10-30-agent-work-endpoints.md) ergänzen die bestehende mTLS-Verwaltung. Angebote enthalten ausschließlich bereits gebundene aktuelle Metadaten, keine Secrets oder Startberechtigung. Durchgängiger Agentenlauf und unabhängiger nativer Jobabschluss bleiben offen.
