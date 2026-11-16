# AP05 / #8: Dateiauswahl, Ausschlüsse und Konsistenzprofil (Teilplan)

## Ziel

#8 Abnahmekriterium 2: eine qualifizierte Dateiauswahl mit Ausschlüssen und ein
Konsistenzprofil für den Linux-Dateiclient — Voraussetzung für „erste echte
Backups von einer echten Quelle" auf das EC:2-Set (Beta-Pfad-Reihenfolge,
Nutzerentscheidung 14.11.2026, Roadmap #30). Live-Dateiprofil nur ausdrücklich
wählbar.

## Anforderungen und Sicherheit

REQ-ARCH-002, REQ-CLIENT-001/002; SEC-006/011/017/018.

- **Auswahlpatterns sind untrusted (SEC-011):** Typ, Größe, Anzahl und
  Pfad-/Muster-Grenzen werden geprüft; Traversal (`..`), Optionsinjektion
  (führendes `-`), NUL/Kontrollzeichen und übergroße Eingaben werden ohne
  Seiteneffekt abgewiesen; doppelte/mehrdeutige Felder scheitern.
- **Konsistenzprofil (REQ-CLIENT-002):** das Live-Dateiprofil ist nur
  ausdrücklich wählbar und ohne transaktionale Zusage; Konsistenzfehler und
  Loglücken bleiben sichtbar (SEC-017). Standardprofil ist das Live-Dateiprofil
  als einziger qualifizierter Modus für Datei-Backups — die Auswahl eines
  anderen Modus wird fail-closed abgewiesen statt still zu degradieren.
- **Keine Freigabe:** die Auswahl erteilt keine Start-, Backend- oder
  Commitfreigabe und ersetzt keine Betriebs- oder Restoregates.

## Dateien und Schnittstellen

1. `internal/state/schema.go` — Schema 18: separate Tabelle
   `policy_selection` (FK `policies`, ein Zeile je Policy, begrenztes
   JSON-Musterfeld, Modus-Spalte) mit expliziter Migration 1–17→18 nach dem
   rename/create/insert-select/drop/PRAGMA-Muster (Copy bytegleich).
2. `internal/state/configuration.go` — der gemeinsame
   `CreateConfiguration`-Owner validiert die Auswahl streng (SEC-011) und
   auditiert sie über das vorhandene Audit-Action-Katalogverhalten; kein
   neues Audit-Action (Schema 18 ohne CHECK-Erweiterung).
3. `internal/state/sourceselection.go` — Abweichung vom ursprünglichen
   Teilplan, sichtbar gemacht und konsistent korrigiert: die Auswahl ist
   **nicht** Teil des unveränderlichen Runtime-Manifests. Sie wird zur
   Ausführungszeit fail-closed aus dem gemeinsamen Store gelesen
   (`Store.SourceSelectionForPolicy`): eine absente Auswahl ist der Nullwert
   (kein stiller Default), ein gespeichertes Modell, das den Vertrag nicht
   mehr erfüllt, scheitert geschlossen. Grund: die Auswahl ist gewöhnliche
   auditierte Konfiguration (je Policy änderbar, ohne das Runtime-Manifest
   neu zu provisionieren); das Manifest bleibt Runtime-Identität
   (Endpoint/Bucket/Prefix/CA).
4. `internal/restic/adapter.go` (`Execute`) — die Engine-Argumentzuordnung
   mappt die Auswahl fail-closed auf `--include`/`--exclude` (keine freien
   Optionen, Muster kommen ausschließlich aus dem validierten Modell, nie
   argv-geformt vom Request).
5. Touchpoints des Schema-Bumps (Checkliste, adaptiert N=18): validateVersion,
   Migrate-Kette, Restore-Kette, `migrateInitial`-Tabelle, Legacy-Drop-Listen
   (catalog_compat, CLI-Migrationstest) und die nativelab-
   `nativeHistoricalJobSchema`-Rekonstruktion.

## Tests

RED zuerst: Muster-Validierungs-Regressionen (Traversal, Optionsinjektion,
Grenzen), Migrations-Regressionen (Prozessverlust, bytegleicher Copy,
Legacy-Drop-Listen) und die Engine-Args-Zuordnung beobachten zuerst die Lücke,
danach grün. Anschließend State-Gesamtsuite, Vet, Format, Race und die
nativelab-Opt-in-Läufe mit frischem Parent.

## Grenzen

Die Browseroberfläche rendert die Auswahl noch nicht (Oberflächenintegration
gehört zu #19 mit Katalogprüfung und echten Browserproben). Der
Witness-Dienst bleibt unverändert. Keine Produktfreigabe, kein Paketabschluss;
die übrigen AP05-Abnahmen (Auftrags-/Statusprotokoll, Wiederverbinden,
Eigentümer-/ACL-/Pfadgrenzen im echten Restore, Start/Stop/Watchdog) bleiben
offen.
