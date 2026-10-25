# Ur-BackupOS

Rocky-basierte Backup-Appliance mit gemeinsamer Oberfläche, Verschlüsselung, Deduplizierung, Kompression und eigenständigen USB-/S3-Archiven. Der aktuelle Stand enthält das technische Konzept, ausführbare Go-Sicherheitsmodelle und die CI-/Buildgrundlage; eine installierbare oder produktionsreife Backup-Appliance liegt noch nicht vor.

[GitHub-Projekt](https://github.com/Skrockle/Ur-BackupOS) · [CI](https://github.com/Skrockle/Ur-BackupOS/actions/workflows/ci.yml) · [Mitarbeit und Releaseablauf](CONTRIBUTING.md) · [Sicherheit melden](SECURITY.md)

- [Technisches Gesamtkonzept](docs/superpowers/specs/2026-10-25-ur-backupos-technical-concept.md)
- [Umsetzungsfolge](docs/superpowers/plans/2026-10-25-implementation-roadmap.md)
- [M0a-Teilplan](docs/superpowers/plans/2026-10-25-m0a-safety-models.md)
- [Ausführungsstand](docs/superpowers/plans/2026-10-25-m0a-progress.md)
- [Verbindliche Sprach- und Wartungsentscheidung](docs/architecture/2026-10-25-language-policy.md)
- [Arbeitsregeln für KI-Agenten](AGENTS.md) und [ausführlicher Agentenleitfaden](docs/development/agent-guide.md)
- [Softwareanforderungen mit Abnahmekriterien](docs/requirements/software-requirements.md)
- [Sicherheitsanforderungen](docs/security/security-requirements.md)
- [Vorlage für Architekturentscheidungen mit Sicherheitsprüfung](docs/architecture/decision-template.md)
- [Prometheus-/Node-Exporter-Architektur](docs/architecture/2026-10-25-prometheus-monitoring.md) und [nächster Go-Metrikteilplan](docs/superpowers/plans/2026-10-25-m0mon-a-metrics-contract.md)
- [Rocky-Testbootstrap](docs/superpowers/plans/2026-10-25-m0b-bootstrap-progress.md) und [versionierte Labor-Monitoringkonfiguration](deploy/monitoring/lab/README.md)

## Gemeinsame Programmiersprache

Go ist verbindlich für alle eigenen Dienste, Agenten einschließlich späterer Mac-Clients, Adapter, Helper und Wartungswerkzeuge. Die gemeinsame Weboberfläche wird mit Go-Templates und eingebetteten HTML-/CSS-Dateien ausgeliefert; kleines JavaScript bleibt auf Browserinteraktion begrenzt. Die bisherige React-/TypeScript-Planung entfällt. Plattforminstaller bleiben dünne Integrationen; Fremdengines werden unverändert eingebunden. [AGENTS.md](AGENTS.md) verankert diese Regeln für weitere Änderungen.

## Sicherheit und Nachweise

Jede Architekturentscheidung bewertet Sicherheits- und Restorefolgen vor ihrer Umsetzung. Anforderungen tragen stabile `REQ-*`-/`SEC-*`-IDs; Teilpläne und Prüfberichte nennen die tatsächlich nachgewiesene Stufe. Modelltest, echter Backendtest und Betriebsfreigabe sind getrennt. Eine Änderung mit wesentlicher offener Sicherheitsfrage erhält keine betroffene Produktionsfreigabe. Neben den M0a-Modellen sind inzwischen begrenzte M0b-Bootstrap-/Monitoringprüfungen nachgewiesen; eine installierbare Backup-Appliance oder Produktionsfreigabe liegt weiterhin nicht vor.

## Lokale Prüfung

Das Modul benötigt mindestens Go 1.26; die gemeinsame Build-/CI-Werkzeugkette ist in [.go-version](.go-version) festgelegt. Die Sicherheitsmodelle nutzen die Standardbibliothek; das interne Monitoringpaket verwendet die festgelegte offizielle Prometheus-Go-Clientbibliothek samt `go.sum`. Mit dieser Werkzeugkette auf dem PATH:

```sh
make check
make fuzz
make dist
```

CI testet nativ auf Linux, Windows und macOS, einschließlich Race Detector auf Linux/macOS, Formatierung, Vet, Parser-Fuzzing, Workflow-Lint und `govulncheck`. Builds decken Linux amd64/arm64, macOS Intel/Apple Silicon und Windows amd64 ab. Entwicklungsbinaries mit Prüfsummen sind CI-Artefakte; der manuelle Releaseworkflow erzeugt nach bestandener CI einen Draft-Prerelease. Es erfolgt kein automatisches Deployment. Tatsächlicher Prüfstand und Grenzen stehen im [CI-Nachweis](docs/development/2026-10-25-ci-status.md).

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

PBS im begrenzten Podman-Dienstcontainer auf Rocky, vollständige Leerlaufmessung einschließlich Monitoring, Unraid-Plugin/Inkrementrestore sowie echte verschlüsselte restic-/PBS-Kopien auf USB und S3 bleiben auszuführen. Die Linux-Testumgebung [ur-backupos-dev](docs/development/2026-10-25-rocky-test-environment.md) ist inzwischen mit SSH, Rootless-Podman und einem unprivilegierten mTLS-Node-Exporter eingerichtet. Lokale Transport-/Rechteprüfungen und synthetische Alarmtests sind bestanden; echte Backup-/Restoretests bleiben offen.

## Optionale Betriebsintegration

Eine konkrete externe Prometheus-/Unraid-Konfiguration ist ein standortbezogenes Extra. Sie gehört nicht zur Produktinstallation oder zum CI-/Releasepfad. Lokale Sonderkonfigurationen unter `deploy/monitoring/unraid/` werden nicht versioniert; private Schlüssel verbleiben außerhalb des Repositorys. Die Nutzerkonfiguration wurde laut Rückmeldung im aktiven Prometheus-Config-Verzeichnis abgelegt und umbenannt; ein erfolgreicher Scrape ist damit noch nicht nachgewiesen. Generische Exporter-/Monitoringverträge werden unabhängig davon weiterentwickelt.
