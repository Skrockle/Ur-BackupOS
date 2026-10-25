# M0mon-a: Ausführungsnachweis

Plan: [Metrikvertrag](2026-10-25-m0mon-a-metrics-contract.md). Ausgangscommit: `84b6f29`; Featurebranch `feat/monitoring-contract`. Nutzerauftrag: autonom im Projekt weiterarbeiten, nur bei Unklarheiten stoppen. Superpowers executing-plans, TDD und unabhängiger Abschlussreview.

Pre-flight: Task 1 produziert SnapshotSource/Store, Task 2 konsumiert exakt diese Schnittstelle. Task 3 dokumentiert nur den internen Vertrag. Keine Integration des fremden Prometheus oder produktive Netzwerkexposition.

Ruling: Im vorhandenen Projektordner auf einem eigenen Featurebranch arbeiten; keine zusätzliche Checkoutkopie, keine fremden Änderungen. Baseline `go test ./...` grün. Keine produktiven Daten/Secrets oder Geräte.

## Aufgaben

- Task 1: complete — zuerst fehlende Typen als RED beobachtet, dann `go test -race ./internal/monitoring` GREEN. Limits, Referenzen, alle Zeitfelder, Pending-/Archivregeln, verschachtelte Kopien und parallele Zugriffe geprüft. Keine produktiven Seiteneffekte.
- Task 2: offen — offizielle Registry/Collector/HTTP-Handler.
- Task 3: offen — Gesamtnachweise, unabhängiger Review und CI.

Abhängigkeit für Task 2: `github.com/prometheus/client_golang` v1.25.0 anhand offizieller GitHub-Release-/Go-Modulmetadaten und Context7 verifiziert; benötigt Go 1.26 und passt zur Projektbasis. Eigene Registry, konstante Gauges und HandlerFor verwenden. Primärquelle: https://github.com/prometheus/client_golang/releases/tag/v1.25.0 und zugehöriges `go.mod`. Keine eigene Expositionsformatserialisierung.
