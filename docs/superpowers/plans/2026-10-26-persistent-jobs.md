# AP02: Persistente Jobsteuerung — Arbeitsvertrag

[Issue #12](https://github.com/Skrockle/Ur-BackupOS/issues/12), [Sicherheitsentscheidung](../../architecture/2026-10-26-persistent-jobs.md). Grundlage: vorhandene private SQLite-/mTLS-Serverbasis und gemeinsame Go-Codebasis. Keine neuen Modulabhängigkeiten und keine produktiven Backends.

## Schnittstellen und Arbeitsschritte

- [x] Schema 2, explizite atomare Migration 1→2 nach verifizierter Onlinekopie und Rückfallgrenzen implementieren; Legacy-/Fremdschemata und DDL-Abbruch prüfen.
- [x] `internal/state` um idempotente Auftragserfassung, typisierte Ressourcen, dauerhafte Claims/Leases/Versuche, Outcome-Abgleich und Controller-Epochen ergänzen. Erst RED, danach GREEN mit echter SQLite.
- [x] `internal/jobs` um vertrauenswürdige Adaptergrenze, Startabgleich, Vorabprüfung und begrenzten Workerbetrieb ergänzen. Kein Erfolg aus bloßem Execute-Return oder unbekanntem Ausgang.
- [x] Tägliche Planung mit eingebetteten IANA-Zonen, persistenter Tagesmarke, DST-Dopplung/-Lücke und begrenztem Nachholen testen.
- [x] Lokale Watchdog-/Freigabegrundlage mit synthetischen Aktionen prüfen; echte plattformspezifische Helperfreigabe ausdrücklich offen halten.
- [x] CLI-Migration und read-only Serverzustände integrieren; Backupbereitschaft bleibt false. Dokumentation, Gesamtprüfungen/CI und GitHub-Nachweise aktualisieren; erst nach tatsächlicher Paketabnahme schließen.

## Abnahme und Wiederanlauf

REQ-JOB-001/002, REQ-NET-002; SEC-012/013/017/020. Konkrete Negativfälle: doppelte ID mit anderer Bedeutung, veralteter Claim, falsche Backendzuordnung, bestätigter Commit vor lokalem Abschluss, unbestätigte Quieszenz, Leaseablauf ohne Entsperrung, Prune gegen aktive Kopie/Restore, maximal drei sichere Wiederholungen und Zeitumstellung.

Quelle/Ziele bleiben anhand bestehender Metadaten referenziert. Scope ist der interne Orchestrierungsvertrag; native restic- und Helperqualifikation folgen AP04/AP05. Migration startet nur explizit mit eigenständiger geprüfter Vorherkopie; bei Fehlern keine Schema-/Datenreparatur raten. Neuöffnung invalidiert Worker-Epochen und verlangt Backendabgleich. Testressourcen ausschließlich eigene Tempverzeichnisse und synthetische Adapterdaten.

## Ausführungsnachweise

27. Oktober 2026, Linux amd64 und Go 1.27.3. [Ausgeführte Tests, Schnittstellen und Grenzen](../../development/2026-10-27-persistent-jobs.md): neue APIs zunächst RED, anschließend Tests mit echter SQLite und synthetischen Engines GREEN. Funktionale Regressionstests für CLI, Serverstatus und verlorene Commitreferenz RED → GREEN. Ganze Suite `go test -count=1 ./...`, `go vet ./...`, `gofmt` und `git diff --check` bestanden. Abrupte separate Testprozesse vor/nach Backendcommit sowie vor Migrationscommit geprüft; keine physische Stromausfallbehauptung.

CLI und read-only Summen sind implementiert. [Implementierungscommit fae85af](https://github.com/Skrockle/Ur-BackupOS/commit/fae85af849945a55940326437e35b9dfdc123a82), [CI 40474422393](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40474422393): alle acht Jobs erfolgreich, einschließlich Tests/Vet auf Linux/Windows/macOS, Race auf Linux/macOS, Format/Fuzz, Advisoryscan, Cross-Builds, Gate und bestehendem Entwicklungspublisher. Windows-Stateintegration bleibt übersprungen/unqualifiziert. Der native Serverbuild meldet den Commit und `modified=false`.

#12 ist auf der beschriebenen Orchestrierungsstufe abgenommen und geschlossen; Abhängigkeiten und Roadmap sind aktualisiert. #13 trägt jetzt `priority:next` und `status:in-progress`. Unabhängiger Sicherheitsreview und native Backend-/Helper-/Restorefreigaben bleiben Folgeabnahmen; `/readyz` bleibt gesperrt. Der Entwicklungsupdater verteilt weiterhin ausschließlich Checker/Updater.
