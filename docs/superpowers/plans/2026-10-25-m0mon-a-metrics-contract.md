# M0mon-a: Go Metrics Contract Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [x]`) syntax for tracking.

**Goal:** Einen begrenzten read-only Prometheus-Metrikvertrag mit korrekter Frische-/Fehlersemantik anhand synthetischer Backupzustände implementieren.

**Architecture:** Ein Go-Snapshotstore validiert und übernimmt unveränderliche Zustandskopien. Ein Collector erzeugt daraus Fachmetriken über die offizielle Go-Clientbibliothek und eine eigene Registry. Ein intern testbarer HTTP-Handler startet keinen Server und führt keine Jobs, Geräte-/Cloudzugriffe oder Datenbankabfragen aus.

**Tech Stack:** Bestehendes Go-Modul, Standardbibliothek, festgelegte kompatible Version von `github.com/prometheus/client_golang` samt `go.sum`; `httptest`, Prometheus-Testutil und Race-Detector.

## Global Constraints

- Bindende Grundlage: [Monitoringentscheidung](../../architecture/2026-10-25-prometheus-monitoring.md), REQ-MON-001–REQ-MON-005, SEC-001/SEC-008/SEC-011/SEC-022. Alle bisherigen Schutzregeln bleiben gültig.
- Keine echte Exposition/Installation: HTTP nur über `httptest`, kein Listener, keine Host-/Cloud-/Repositorydaten und keine neue ausführbare Datei. mTLS-/Firewall-/Node-Exporterabnahme folgt auf Rocky, produktiver Listener in M1.
- Maximal 256 Policies, 256 Ziele, 1.024 konfigurierte Policy-Ziel-Paare und 20.000 eigene Zeitreihen. IDs maximal 64 ASCII-Zeichen aus `[a-z0-9][a-z0-9_-]{0,63}`, vom späteren Controller als nicht sprechende Objektkennungen vergeben. Kein Übernehmen sprechender Fremdkennungen.
- Labels ausschließlich `policy_id`, `target_id`, `kind`; `kind` ist eine feste Enumeration. Keine Job-/Snapshot-IDs, Pfade, Secrets oder dynamischen Fehlermeldungen.
- Zeitstempel als Unix-Sekundenwerte, nie als explizite Sampletimestamps. Go-Nullzeit bedeutet „noch nie“ und exportiert 0. Bei ungültigem Zustand nur Snapshotstatus/-zeit exportieren.
- Scrape verändert weder Snapshotzeit noch Fachzustand. Keine Reparatur, Konsistenzaktion, Jobsteuerung, SQLite-Schreibtransaktion oder externe Probe im Collector.
- Go-Versionanforderung aus `go.mod` beachten. Bibliotheksversion vor Einführung anhand Primärquelle/Context7 verifizieren, exakt festlegen und im Arbeitsnachweis mit Quelle dokumentieren. Keine unkontrollierte `latest`-Abhängigkeit.
- Das Projekt ist inzwischen in Git versioniert. Umsetzung auf `feat/monitoring-contract`; Fortschritt und Testbelege in `docs/superpowers/plans/2026-10-25-m0mon-a-progress.md` führen. Die frühere Aussage „kein Git vorhanden“ ist historisch.

## Dateiverantwortung und Schnittstellen

Create `internal/monitoring/snapshot.go`, `snapshot_test.go`, `collector.go`, `collector_test.go`, `handler.go`, `handler_test.go`; Modify `go.mod`, Create/Modify `go.sum`; Modify `README.md`, Roadmap und M0mon-a-Fortschrittsdokument. Keine Änderungen an den vorhandenen Speicher-/Archiv-/Clientmodellen für diese Aufgabe.

Alle Typen liegen im Paket `monitoring`. Festgelegte Verträge:

```go
type Policy struct {
    ID string
    LastBackupSuccess, LastAgentSeen time.Time
}
type CheckKind string // ausschließlich "structure" oder "content"
type Check struct { Kind CheckKind; LastSuccess time.Time }
type TargetKind string // ausschließlich "local", "usb" oder "s3"
type Target struct { ID string; Kind TargetKind; Checks []Check }
type PointState struct {
    PolicyID, TargetID string
    RecoveryPoint, LastArchiveSuccess, OldestPending, LastRestoreTest time.Time
    RPOTarget time.Duration
    PendingPoints uint64
}
type Snapshot struct {
    ObservedAt time.Time
    Valid bool
    Policies []Policy
    Targets []Target
    Points []PointState
    JobsRunning, JobsFailed uint64
}
type SnapshotSource interface { Snapshot() Snapshot }
// NewStore() *Store
// (*Store).Publish(Snapshot) error
// (*Store).Snapshot() Snapshot
// NewHandler(SnapshotSource) (http.Handler, error)
```

Ein Paar in `Points` repräsentiert eine konfigurierte Zuordnung, nicht einen einzelnen Sicherungspunkt. Lokale Ziele erzeugen keine Archivfamilien. Jede Policy-/Zielkennung ist eindeutig, jedes Paar nur einmal vorhanden und referenziert vorhandene Objekte. Pro Ziel genau ein `structure`- und ein `content`-Prüfwert, jeweils auch mit Nullzeit zulässig. `RPOTarget` ist positiv; alle nicht null gesetzten Zeiten sind höchstens `ObservedAt`. Ein gültiger Snapshot benötigt positive `ObservedAt`-Zeit. `PendingPoints > 0` verlangt `OldestPending`; bei 0 muss `OldestPending` Nullzeit sein. Lokale Paare führen keine ausstehenden Archivpunkte/-zeiten und keinen Archivabschluss.

Ein neuer Store beginnt ungültig ohne Fachwerte. `Publish` prüft vor Materialisierung der Collectorwerte und kopiert alle Slices. Bei Fehler wird der Store ungültig und verwirft seine Fachwerte; die letzte erfolgreiche Snapshotzeit bleibt als Diagnose erhalten. Ungültige Eingaben werden nicht abgeschnitten oder mit bisherigen Fachwerten als Erfolg weitergeführt. `Snapshot` liefert eine konsistente unabhängige Kopie. Einen vom späteren Controller bewusst ungültig gemeldeten Zustand genauso behandeln. Alter gültiger Daten bleibt am unveränderten Zeitstempel erkennbar; Alarmregeln müssen darauf reagieren.

## Task 1: Snapshotgrenzen und Zustandssemantik

**Files:** Create `internal/monitoring/snapshot.go`, `internal/monitoring/snapshot_test.go` und Fortschrittsdokument.

**Interfaces:** Produces alle obigen Zustandstypen, `NewStore`, `Publish`, `Snapshot` und `SnapshotSource`. Consumes keine fremden Pakete außer Standardbibliothek.

- [x] Tests schreiben: initial ungültig; gültiges lokales/USB-/S3-Paar; noch nie erfolgreich; unbekannte/doppelte Referenzen und Prüftypen; leere/zu lange/ungültige IDs; fehlende/unplausible Zeiten; RPO 0; widersprüchliche Pendingwerte; Grenzwert und Überschreitung aller drei Objektlimits. Korrekte Daten bei abgelaufener Zeit nicht eigenmächtig als neu markieren.
- [x] `go test ./internal/monitoring` ausführen; erwartetes RED wegen fehlender Typen/Funktionen dokumentieren.
- [x] Validierten Store mit atomarer Zustandsübernahme und vollständigen Kopien implementieren. Errors enthalten weder untrusted Objektinhalte noch Secrets.
- [x] Tests um Mutation der ursprünglichen/abgeholten Slices, gleichzeitiges Publish/Snapshot und Fehler nach vorher gültigem Zustand ergänzen; bei Fehler ausschließlich ungültigen Zustand/alte Snapshotzeit erwarten.
- [x] `go test ./internal/monitoring` und `go test -race ./internal/monitoring` ausführen; erwartetes PASS einschließlich Negativfälle dokumentieren.

## Task 2: Prometheus-Collector und begrenzter interner Handler

**Files:** Create `internal/monitoring/collector.go`, `collector_test.go`, `handler.go`, `handler_test.go`; Modify `go.mod`, Create `go.sum`.

**Interfaces:** Consumes `SnapshotSource` aus Task 1. Produces `NewHandler(SnapshotSource) (http.Handler, error)`; Collector bleibt paketintern. Der Konstruktor lehnt eine fehlende Quelle ab.

- [x] Kompatible offizielle `client_golang`-Version verifizieren, exakt im Go-Modul aufnehmen und Abhängigkeiten mit Quellen-/Versionsbeleg protokollieren. Keine produktive Netz-/TLS-Konfiguration als Nebeneffekt.
- [x] Expositionstests mit `GatherAndCompare`/Lint bzw. echter Handlerantwort schreiben: Familien/HELP/TYPE, erlaubte Labels, Sekunden/Nullzeiten, lokale versus Archivfamilien, Snapshot ungültig, entfernte Objekte, maximale Serienanzahl und keine geheimen Markerinhalte.
- [x] `go test ./internal/monitoring` ausführen; funktionales RED für fehlenden Collector/Handler dokumentieren.
- [x] Eigene Registry und Collector auf konsistentem Snapshot implementieren; keine globale Registry, kein Labelzustand aus vorherigen Scrapes. Die im Architekturpapier aufgeführten Fachfamilien erzeugen, Snapshot nur einmal je Sammlung lesen. Gültigkeits-/Zeitfamilien auch bei initial ungültiger Quelle liefern.
- [x] Handler ausschließlich für GET ohne Queryparameter bereitstellen; sonst feste Fehler ohne Eingabereflexion. Maximal zwei gleichzeitige Abfragen, fünf Sekunden Antwortfrist und keine Admin-/Debug-/Proxyroute. Bibliothekslimits mit passenden HTTP-Servergrenzen in M1 kombinieren; Tests dürfen keine unkontrolliert blockierende Quelle einführen.
- [x] Testen, dass wiederholte Scrapes Zeiten/Jobs unverändert lassen, fehlgeschlagenes Publish keine grünen Fachwerte liefert und aus HTTP-Parametern keine neuen Targets/Labelwerte entstehen. Parallele Abfragen müssen konsistente Snapshots liefern und Überlast begrenzt ablehnen.
- [x] `go test ./internal/monitoring` und `go test -race ./internal/monitoring` ausführen; PASS und Expositions-/Ressourcengrenzen dokumentieren. Fremde Quellenimplementierungen müssen die hier geltenden Objektlimits ebenfalls durchlaufen; keine ungeprüfte Umgehung des Stores.

## Task 3: Nachweise und Integrationsvertrag

**Files:** Modify `README.md`, `docs/superpowers/plans/2026-10-25-implementation-roadmap.md`; Create/Modify Fortschrittsdokument.

**Interfaces:** Consumes fertiges internes Paket und Handler. Produces dokumentierte Aufruf-/Integrationsgrenzen für M0b/M1, keinen produktiven Monitoringdienst.

- [x] Testfixtures mit synthetischen Kennungen für frisch, noch nie erfolgreich, veraltet und nach Fehler ungültig dokumentieren; `ObservedAt` darf durch HTTP nicht fortgeschrieben werden. Regeltests mit echtem Prometheus/promtool bleiben späterer eigener Integrationsnachweis.
- [x] Gesamtsuite `go test ./...`, `go vet ./...`, `gofmt -l cmd internal` sowie Race-Prüfung des neuen Pakets ausführen; Formatprüfung ohne Ausgabe, Tests/Vet PASS erwarten.
- [x] Vorhandene CLI für linux/amd64, windows/amd64, darwin/arm64 und darwin/amd64 mit `CGO_ENABLED=0` bauen; neues Paket zusätzlich mittels Cross-Compile der Tests mit `go test -c` für dieselben Ziele prüfen. Fremde Testbinaries nicht als ausgeführte Tests bezeichnen.
- [x] Änderung gegen REQ-MON/SEC-022 prüfen und eine unabhängige Codeprüfung nach Ausführungsworkflow durchführen; wesentliche Befunde mit reproduzierenden Tests beheben. Keine Behauptung eines mTLS-/Host-/Backendnachweises.
- [x] Ergebnis und offene Grenzen festhalten: M0mon-a nur Modell-/HTTP-Testvertrag; Node Exporter/systemd/SELinux/mTLS/Firewall/echte Collectorlast auf Rocky in M0b. Echte persistente Jobereignisse, Monitoringlistener und Prometheus-Alarme erst in M1, S3-/Unraid-Erweiterung in M2.

## Anschluss an die Linux-Abnahme

Vor einer schreibenden M0b-Ausführung einen separaten Laufzeitteilplan mit exakten Testhost-/Geräte-/Paketidentitäten erstellen. Er muss Bootstrap/Entfernung des Node-Exporter-Dienstes, Managementbind/TLS/Firewall, native Collectorwerte, Controllerausfall, Zertifikatsfehler/-wechsel, Scrapelast und gemeinsame PBS-Leerlaufmessung enthalten. Der Nutzer hat `ur-backupos-dev` unter `192.168.1.173` bereitgestellt; [Bestandsaufnahme](../../development/2026-10-25-rocky-test-environment.md) liegt vor. Paketquellen/-versionen, freigegebene Testressourcen und externer Scraperzugang bleiben vor entsprechender Ausführung festzulegen; keine erfundenen Linux-Ergebnisse.
