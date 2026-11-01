# Gemeinsame Inhaltsströme für literale Restoreauswahl

1. November 2026, #17/#14/#15. [Architektur und Sicherheitsbewertung](../architecture/2026-11-01-restore-selection-streams.md). REQ-ARCH-002, REQ-RESTORE-001/002; SEC-003/006/008/011/012/016/020.

Der gemeinsame Verifikationsowner verwendet jetzt `compareRestoreSelection`. Ganze Root bleibt ein nativer TARaufruf; neue interne Teil-Auswahlprüfung verwendet ein TAR pro gewähltem Verzeichnis oder einen exakten Rohdatenstrom pro gewählter Datei. Höchstens 32 kanonische minimale Auswahlen, kein Prozess pro enthaltene Datei. Symlinks und notwendige Eltern bleiben im vollständigen Pflichtmetadaten-/Ziel-FDabgleich, ohne sie als Datei zu öffnen. Keine Daten einer ungewählten Datei streamen. Die volle begrenzte authentifizierte Metadateninventur bleibt verpflichtend.

Die interne Enginegrenze erlaubt nur den festen Dumpbefehl, vollständige Snapshot-ID, kanonische Root und absolut verankerten Literalpfad. Dump interpretiert Dateinamen mit `*`, `?`, `[]` als Namen, nicht als Restore-Includepattern. Zusätzliche Optionen, Traversal, Alias-/Kontrollzeichen, ungültige UTF-8-Root und ungebundene Punktbezeichnungen scheitern vor nativer Ausführung. Reale frische Punkt-/Claim-/Vault-/Zielprüfungen verbleiben unverändert beim gemeinsamen Owner.

Die Dateiprüfung verlangt exakte Länge und EOF; TAR bleibt an exakte vollständige Nachkommen gebunden. Callback muss genau einmal erfolgreich konsumiert sein; unbestätigter Verbrauch, Wiederholung oder vom Producer unterschlagener Verbraucherfehler ergeben keinen Erfolg. Jeder erwartete Dateidigest genau einmal; Whole-Root-Fakten und Katalog-/Abschlussfingerprints bleiben unverändert. Bestehender Pipe-/Prozessowner verlangt weiterhin tatsächliche Ruhe und joint alle Beteiligten.

## Tatsächliche Nachweise

- Go-Gesamttests und Vet bestanden; gesamtes Resticpaket unter Race bestanden in 7,417 s.
- Finale zusätzliche Stream-/Argument-/1.000-Dateien-Proben unter Race bestanden in 1,098 s. Ein gewähltes Verzeichnis mit 1.000 Dateien verursacht genau einen Stream. Ganze Root liefert dieselben Fakten wie der bisherige TARverifier.
- Leere Datei/Verzeichnis, gemischte Auswahl, Symlink-only, notwendige Eltern, abgeschnittene/zusätzliche Rohdaten, unvollständiger Verbrauch, falscher Digest, fehlender/doppelter Callback, unterschlagener Verbraucherfehler, nativer Fehler und Kontextverlust getestet. Bestehende strenge TAR-Negativfälle bleiben gemeinsam verwendet.
- Native Rocky10-Nachprüfung des tatsächlich geänderten Whole-Root-Owners, automatischer Restore/Neustart-Reconciliation und separate Engine-Auswahlprobe unter Race terminal **70,168 s PASS**: Runnerfälle 61,31 s, Engineprobe 7,83 s. [Bereinigter Beleg](evidence/2026-11-01-selection-stream-native-race.txt). Keine Produktcodeänderung danach; zusätzliche 1.000-Dateien-Probe ist nur Testcode.
- Windows/amd64 und macOS/arm64 gebaut. Engine-/Helperpins unverändert; kein neues vollständiges natives Gesamtprofil behauptet.

## Offener Anschluss

Selektive automatische Ausführung bleibt deaktiviert. Format-1-Launcher, Prozess-/Recoveryadmission und Claimfähigkeiten erlauben weiter ausschließlich ganze Root. Nächster Block muss das explizit versionierte Helperprofil, Existenz-/Typ-/Auswahlprüfung **vor** Ziel-/Startautorität und tatsächliche selektive Prozess-/Root-/Inhalts-/Abschluss-/Recoveryintegration qualifizieren. Die interne Streamprüfung und isolierte CLIprobe ersetzen diesen Lauf nicht. Öffentliche Vorschau/UI/API, RTOdarstellung, Bedienung unvollständiger Ziele, weitere Metadaten-/Plattform-/Ausfall-/Betriebsgates bleiben offen. Kein Nachweis für 192.168.1.173 und keine Paket-/v1-Abnahme.
