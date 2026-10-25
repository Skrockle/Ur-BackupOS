# M0mon-a: Ausführungsnachweis

Plan: [Metrikvertrag](2026-10-25-m0mon-a-metrics-contract.md). Ausgangscommit: `84b6f29`; Featurebranch `feat/monitoring-contract`. Nutzerauftrag: autonom im Projekt weiterarbeiten, nur bei Unklarheiten stoppen. Superpowers executing-plans, TDD und unabhängiger Abschlussreview.

Pre-flight: Task 1 produziert SnapshotSource/Store, Task 2 konsumiert exakt diese Schnittstelle. Task 3 dokumentiert nur den internen Vertrag. Keine Integration des fremden Prometheus oder produktive Netzwerkexposition.

Ruling: Im vorhandenen Projektordner auf einem eigenen Featurebranch arbeiten; keine zusätzliche Checkoutkopie, keine fremden Änderungen. Baseline `go test ./...` grün. Keine produktiven Daten/Secrets oder Geräte.

## Aufgaben

- Task 1: complete — zuerst fehlende Typen als RED beobachtet, dann `go test -race ./internal/monitoring` GREEN. Limits, Referenzen, alle Zeitfelder, Pending-/Archivregeln, verschachtelte Kopien und parallele Zugriffe geprüft. Keine produktiven Seiteneffekte.
- Task 2: complete — fehlende Collector-/Handlerfunktionen als RED beobachtet. Danach Pakettests mit Race Detector GREEN: 13 Gaugefamilien, ausschließlich erlaubte Labels, nie erfolgreiche Werte 0, entfernte Objekte verschwinden, invalide Quellen liefern nur Status/Zeit. Bei maximaler Objektkonfiguration 7.172 Serien, unter der 20.000-Grenze. Fremde Quellen werden erneut geprüft.
- Task 3: complete — Abschlussreview, lokale Gesamtprüfung und native GitHub-CI einschließlich Referenzhärtung bestanden.

Abhängigkeit für Task 2: `github.com/prometheus/client_golang` v1.25.0 anhand offizieller GitHub-Release-/Go-Modulmetadaten und Context7 verifiziert; benötigt Go 1.26 und passt zur Projektbasis. Eigene Registry, konstante Gauges und HandlerFor verwenden. Primärquelle: https://github.com/prometheus/client_golang/releases/tag/v1.25.0 und zugehöriges `go.mod`. Keine eigene Expositionsformatserialisierung.

HTTP: nur GET /metrics ohne Queryparameter, fixe Fehler ohne Eingabereflexion; keine Default-/Process-/Go-Registry. Bibliotheksseitig zwei aktive Abfragen und fünf Sekunden Antwortfrist; Zeitlimit mit verkürzter privater Testkonfiguration nachgewiesen. Auch nach HTTP-Timeout bleiben die zwei noch arbeitenden Sammlungen in der Parallelitätsgrenze. Testquellen sind immer zeitlich begrenzt und werden freigegeben. SnapshotSource muss weiterhin zeitnah, ohne I/O und mit unabhängigen Slices liefern; ein HTTP-Timeout beendet keine beliebige blockierte Go-Funktion. Das echte Server-/mTLS-/Clientlimit folgt in M1.

## Gesamtprüfung

`make check dist` mit Go 1.27.3 auf macOS arm64 bestanden: Formatierung, Vet, gesamte Suite mit Race Detector und Coverage; Monitoringpaket 98,5 % Statement-Coverage. CLI weiterhin für Linux amd64/arm64, Windows amd64 und macOS amd64/arm64 gebaut. Zusätzlich Testbinaries des Monitoringpakets für alle fünf Kombinationen mit `CGO_ENABLED=0` erfolgreich kompiliert; fremde Binaries nicht ausgeführt. `govulncheck` v1.9.0 nach Aufnahme der Abhängigkeiten: keine bekannten Schwachstellen gefunden. Workflow-Lint und geänderte Dokumentlinks geprüft.

Integrationsvertrag: [interner Monitoringbaustein](../../development/monitoring-contract.md). Synthetische Zustände frisch, noch nie erfolgreich, alt, ungültig und entfernt sind getrennt. Echte Persistenz, Frische-/RPO-Alarmregeln, mTLS-Listener und Backend-/Restoreprüfungen bleiben offen; kein betrieblicher Nachweis aus diesen Tests.

## Unabhängiger Abschlussreview

Keine kritischen oder wichtigen Funktions-/Sicherheitsdefekte im Review gefunden; zwei Hinweise wurden als Minor eingestuft. Der Reviewer führte die Pakettests mit Race Detector eigenständig erfolgreich aus und prüfte die Semaphore-/Timeout-Reihenfolge der gepinnten Bibliothek.

Final: Ruling: Hinweis zu überlangen Paarreferenzen auf wichtig hochgestuft — SEC-011 verlangt Eingabegrenzen vor proportionaler Verarbeitung; vorheriger Map-Hash skalierte mit der Länge unbekannter Strings. Test `TestPairIdentifiersAreBoundedBeforeReferenceResolution` mit synthetischen 1-MiB-IDs reproduziert zuerst RED (erst allgemeiner Referenzfehler), anschließend frühzeitige feste ID-Prüfung vor Mapzugriff ergänzt. Kosten einer zu strikten Interpretation: nur klarere frühe Ablehnung ohnehin unzulässiger IDs; zulässige Kennungen bleiben unverändert.

Final: minor (deferred): Ein zusätzlicher Expositionstest mit drei verschiedenen nicht null gesetzten Recovery-/Archivabschluss-/Restorezeiten würde spätere Feldverwechslungen stärker absichern. Aktuelle Feldzuordnung wurde unabhängig als korrekt geprüft; der allgemeine Familien-/Zeit-/RPO-Nachweis besteht. Keine derzeitige falsche Backend-/Restoreaussage aus diesem Testhinweis abgeleitet.

Final: fixed oversized pair hashing — `TestPairIdentifiersAreBoundedBeforeReferenceResolution` RED→GREEN, anschließend `make check` vollständig grün (Race Detector einschließlich aller Modelle). Kein zweiter Reviewdurchlauf nötig.

GitHub: [PR #5](https://github.com/Skrockle/Ur-BackupOS/pull/5), erster nativer [CI-Lauf 40213222438](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40213222438) vollständig bestanden. [Finale Ressourcenhärtung: CI 40213421322](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40213421322) ebenfalls vollständig grün für Commit `fbea632d3828cda5606fb65316404ff71dc9dcbc`: alle drei nativen Testplattformen, Formatierung/Fuzz/Workflow-Lint, Sicherheitsprüfung, Cross-Builds und CI-Gate.
