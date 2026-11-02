# Bereinigtes Katalogpayload für die native Ergebnisablage

2. November 2026, #17/#19. Entwicklungsentscheidung für Schritt 3 des [Katalogplans](2026-11-02-native-catalog-browser.md). REQ-RESTORE-001/002, SEC-006/008/011/016/020/021.

## Entscheidung und Schutzprüfung

Die künftige private Ergebnisablage speichert ausschließlich die bereinigte Anzeigeprojektion des vollständig authentifizierten nativen Katalogs: relative Pfade/Namen, Typ, Dateigröße, UTC-mtime und abgeleitete literale Syntaxselektierbarkeit. Keine Kopie nativer Eigentümer, Xattrs, Linkziele, Rootpfade, Baum-/Blockreferenzen. Ein eigener versionierter kanonischer Codec erhält den vollständigen Parentgraph und dieselbe feste Verzeichnisprojektion. Originale Metadaten-/Restorefreigaben werden weiterhin am nativen Restoreowner geprüft; Anzeigeinformationen verleihen keine Startautorität.

Untrusted sind Eingabebytes und gespeicherte Payloads. Feste Grenzen: 64 MiB kodierte Daten, 100.000 Einträge, 4.096 Byte pro Pfad, maximal 64 Separatoren und 1 PiB logische Dateibytes. Decoder zählt Einträge vor weiterer Strukturallokation, verweigert unbekannte/doppelte Felder, Null/fehlende Listen, fremde Formate, nichtkanonische Reihenfolge/Zeiten/Bytes, doppelte Pfade, fehlende oder nichtverzeichnishafte Eltern. Symlinks bleiben Blätter; Selektierbarkeit wird aus dem gemeinsamen Literalpfadvertrag abgeleitet und beim Lesen gegengeprüft. Keine gefälschte Selektierbarkeit aus gespeichertem Inhalt.

Kodierung erfolgt eintragsweise mit Gesamtbudget, nicht durch vorheriges Marshalen einer unbeschränkt großen Gesamtliste. Ausgabe und eingelesene Strukturen sind defensive Kopien. Seitenausgabe bleibt 25 Einträge/1 MiB, dirs zuerst, danach Byteordnung; reine Operation ohne Dateisystem, Secret, Claim, Prozess oder Mutation.

## Integration und Grenzen

Dieser Codec ist nur das private Anzeigeformat. Der native Ergebnisowner muss separat unveränderlichen Point-/Intent-/Runtime-/Claimbeleg, vollständige Ruhe, Store.Resolve, Größen-/Anzahl-/Altersquota und qualifizierte Ablauf-/Retentionbehandlung liefern. Vor Seitenlesen aktuelle Rechte/Point-/Zielbindung und belegte Fertigstellung prüfen. Codecvalidität, SHA oder Jobstatus allein authentifizieren keinen Inhalt. Noch kein neuer Endpunkt, Cacheverzeichnis, Hostprozess oder nativer Catalogjobstart. Go-/Race-/Fuzz-/Grenz- und roundtrip-Seitenvergleiche sichern diesen Baustein; spätere tatsächliche Native-/Recovery-/Browserproben bleiben Pflicht.
