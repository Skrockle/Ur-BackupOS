# Lokale Quellprofile und native FD-Auswahl

AP05/#15, REQ-CLIENT-002, SEC-006/008/011/016/017. Entwicklungsnachweis auf **Rocky10, 192.168.1.119**, 30. Oktober 2026. Keine Ausführung auf Labor-VM 192.168.1.173.

`internal/sourceprofile` bindet ein privates lokales Profil an die gemeinsamen `agentwire.Binding`-Kennungen. Format 1 speichert explizite Live-Dateikonsistenz, 1–32 relative Auswahlen, höchstens 64 literale Ausschlüsse und die native Geräte-/Inodeidentität der kanonischen Wurzel. Gemeinsamer `privatefs`-Bundleowner statt zweitem Konfigurationsspeicher. Profilanlage/Wiederöffnung prüfen die Trennung von State, Runtime, Schlüsseln und Profilbundle. Die gehaltene `os.Root`-Instanz prüft aktuelle Identität und sichere relative Auswahl. Kein neuer öffentlicher API-/CLI-Startpfad und keine automatische Secretfreigabe.

Der Regressionstest für Wiederöffnung nach Roottausch schlug zunächst fehl und besteht mit persistierter Identität. Weitere Tests prüfen Profilbindung, explizite Konsistenz, Traversal/Glob/Duplikate, Zwischenlinkausbruch, Symlinkroot, Schutzpfadüberlappung, unveränderliche Anlage und geschlossenen Handle. Ein Blatt-Symlink ist als Metadatum zulässig; sein Ziel wird damit nicht zur freigegebenen Quelle.

## Echter nativer Versuch

`TestNativeBackupThroughHeldSourceDescriptor` verwendet ausschließlich neu angelegte synthetische Dateien und das fixierte restic-0.19.1-ubos.1-Profil aus [deploy/backends](../../deploy/backends/README.md). Rootverzeichnis öffnen, ursprünglichen Pfad umbenennen, dort fremde Ersatzdaten anlegen. Zwei getrennte Fälle:

1. Nackter `/proc/self/fd/4`: Exit 0 und Snapshot, aber null Dateien/null Datenbytes. Der vollständige Dateiabschlussparser weist das Ergebnis zurück. Dies erklärt den zunächst fehlgeschlagenen Versuch; es war keine fehlende JSON-Option.
2. Feste Auswahl von `approved.txt` und `outside-link` unter dem gehaltenen Deskriptor: genau eine reguläre Datei, ursprünglicher Inhalt, Link bleibt Link. Separater Restore mit `--verify --overwrite never` in neues Ziel; Typ-/Inhalt-/Metadatenmanifest identisch. Ersatzdaten und außerhalb liegender Linkzielinhalt werden nicht gesichert.

FD4 gilt nur im Labor, dessen Passwort FD3 belegt. Produktive FD-Belegung ist anders. Keine Aussage über rekursive Sicherheit bei gleichzeitiger Mutation unterhalb der Wurzel; kein Beweis für Rootmetadaten, ACLs/Eigentümer, Mount-/Dateisystem-UUID oder Snapshots. Kein generischer FD-Pfad wird als freigegebener Backupstart angeschlossen. Die [Entscheidung](../architecture/2026-10-30-agent-source-profiles.md) hält diese Sperren fest.

## Ausgeführte Prüfungen

- Go 1.27.3: `go test ./...` und `go vet ./...` bestanden.
- Profiltests und nativer Descriptor-Backup-/Restoretest mit Race-Detector bestanden. [Bereinigter Nachweis](evidence/2026-10-30-sourceprofiles-checks.txt).
- `GOOS=windows GOARCH=amd64 go build ./...` und `GOOS=darwin GOARCH=arm64 go build ./...` bestanden. Keine Plattformlaufzeitfreigabe daraus.
- CI des vorherigen Commits `1ba9939`, Lauf `41035654575`, geprüft: Jobs ohne ausgeführte Schritte; Checkannotation meldet fehlgeschlagene Kontozahlung/Ausgabenlimit. Abrechnung unverändert. Kein CI-Erfolg behauptet.

## Offene Produktarbeit

Die Profile sind Vorbereitung für den bestehenden gemeinsamen Go-Agenten, kein fertiger Linux-Client. Native sichere Auswahlexpansion/Ausschlusssemantik, qualifizierter Mount-/Snapshotowner, Controller-/Leaseverlust mit lokalem Watchdog, Secretübergabe und unabhängiger Backendabschluss fehlen weiterhin. AP03/AP04/AP05 bleiben offen; Windows, QTS/QuTS hero, vollständige Metadaten-/Ausfallmatrix und echte VM-/Hardwaregates bleiben verbindlich. Keine v1-/Produktfreigabe aus diesem Teilblock.
