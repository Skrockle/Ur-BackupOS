# Begrenzte Directoryprojektion für den nativen Dateikatalog

2. November 2026, #17/#14/#19. [Gesamter Teilplan und Sicherheitsprüfung](../architecture/2026-11-02-native-catalog-browser.md).

## Befund und Implementierung

Die fixierte native restic-Engine nimmt auch beim Kataloglesen einen Repository-Readlock. Eine unkoordinierte synchrone Browser-Secretpipeline wäre mit der bestehenden tatsächlichen Lockabwesenheitsprüfung des Jobowners nicht konsistent. Deshalb bleibt die eigentliche native Katalogbeschaffung an einen geplanten eigenen Metadatenauftrag im bestehenden Store/Runner gebunden. Keine Abschwächung der Lock-/Claim-/Recoveryprüfung und kein --no-lock.

Implementiert ist zunächst ausschließlich die gemeinsame reine Directoryprojektion auf dem vollständig authentifizierten bestehenden Restorekatalog. Direkte Kinder, Verzeichnisse zuerst und anschließend stabile Byteordnung, feste 25er-Seiten, tatsächliche Gesamtzahl sowie begrenzte Vor-/Folgeoffsets. Leere Verzeichnisse liefern eine explizite leere Liste; ungültige/leere Folgeseiten werden verweigert. Symlinks werden als Symlinks dargestellt und niemals verfolgt.

Die Ausgabe enthält nur relativen Pfad/Namen, Typ, Dateigröße, mtime/UTC und die Beobachtung, ob der Name im vorhandenen Literalprofil syntaktisch auswählbar wäre. Das ist keine Restorefreigabe, Eigentümer-/ACLqualifikation oder native Inhaltsprüfung. Auch Kontrollzeichen-/Backslashnamen bleiben als Daten unterscheidbar, aber nicht als unterstützte Literalwahl behauptet. Private Source-Rootnamen, Linkziele, UID/GID, Attribute, Chunk-/Tree-/Snapshotdigests fehlen. Kein Lesen des Originaldateisystems, keine Prozesse, Secretgrants, Claims, Ziel-/Journalanlage oder neue öffentliche Route.

Vorhandene 100000-Entry-/64-MiB-Kataloggrenzen bleiben erhalten; zusätzlich maximal 1 MiB serialisierte Seite. Ungültige Metadaten, Pfad-/Parentwidersprüche, Traversal und fehlende Verzeichnisse ergeben keinen partiellen Erfolg. Validierung kopiert die Attributreihenfolge, weil der bestehende Metadatenvalidator diese kanonisiert: gleichzeitige Seitenleser verändern den zugrunde liegenden Katalog nicht.

## Tatsächliche Nachweise

Synthetische native Tree-JSON-Fixtures durch denselben strengen Katalogbuilder, keine echten Repository-/Backupdaten:

- 58 direkte Kinder über drei stabile Seiten, Unterverzeichnis/leer, Unicode, literal !/[/*/?, Zeilenumbruch/Backslash, Größen/mtime und defensive Ergebniswerte.
- Traversal, absolute/unkanonische/nicht vorhandene Pfade, Datei/Symlink als Verzeichnis, ungültige Offsets, Abbruch, kaputte Metadaten und künstliche Kinder unter einem Symlink verweigert.
- Private Root-/Link-/Eigentümer-/Attribut-/Chunkdaten fehlen im JSON. Acht gleichzeitige Leser mit mehreren Durchläufen; ursprüngliche Attributreihenfolge unverändert.
- Gesamte Go-Tests und Vet bestanden; vollständiger restic-Paket-Race PASS **8,099 s**.
- `FuzzRestoreDirectory` zehn Sekunden, zwei Worker, **11823 Ausführungen**, PASS **10,107 s**. Der neue Fuzztarget ist im vorhandenen make fuzz / Linux-CI-Owner ergänzt.

Dies ist eine Modell-/Komponentenprüfung, kein nativer Dateibrowser- oder VM-Nachweis. Die bisher separat qualifizierten tatsächlichen API-/Webformular-Restores werden dadurch nicht verändert.

## Weiterer Pflichtumfang

Dauerhafte Metadatenabsicht/eigenes Kind und explizite Migration, exakte private Fähigkeiten, tatsächliche native Execute-/Inspect-/Ergebnis-/Recoveryintegration am gemeinsamen Runner, berechtigtes Lesen gebundener Katalogresultate und die echte Dateibaumoberfläche bleiben erforderlich. Cachegröße/-anzahl/-alter/Retention, Parallelität mit Backupanfragen, Widerruf und Prozess-/Neustartfehler müssen tatsächlich qualifiziert werden. Nicht durch manuelle Pfadeingabe oder diesen reinen Baustein für erledigt erklären. Alle bisherigen Plattform-/ACL-/Volume-/Ausfall-/unabhängigen Betriebs-/Labor-VM-Gates bleiben offen; keine AP08-/v1-Abnahme.


## Fortsetzung: privates bereinigtes Anzeigeformat

Nach dem oben beschriebenen Projektionsblock sind die [dauerhaften Catalogabsichten mit Schema 13](2026-11-02-catalog-intents.md) umgesetzt. Dazu ist [CI 41369765115](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41369765115) terminal erfolgreich, alle acht Jobs. Damit ist die native Catalogausführung weiterhin nicht implementiert.

Der nächste Baustein ist das [private Anzeige-Payloadformat](../architecture/2026-11-02-catalog-display-payload.md), Format 1. Native Projektion und künftig eingelesene Katalogresultate teilen denselben bereinigten Parentgraph und denselben Seitencode. Nur Pfad/Name, Typ, Dateigröße, UTC-mtime und abgeleitete Syntaxselektierbarkeit werden kodiert. Kein nativer Root, Linkinhalt, Eigentümer, Attribut oder Block-/Baumdigest. Verzeichnisse bleiben implizite Eltern, Symlinks Blätter, leere Listen explizit.

Kanonische Byteordnung nach Pfad, exakt definierte Felder und Zeitdarstellung; unbekannte/doppelte Felder, fehlende/Null-Listen, doppelte/ungeordnete Pfade, fehlende oder Symlinkeltern, gefälschte Selektierbarkeit, Traversal, Größe/Tiefe und Abbruch werden verweigert. Einträge werden unter 64 MiB Gesamtbudget einzeln kodiert. Der Decoder zählt vor weiterer Eintragsallokation; maximal 100.000 Einträge, 4.096 Byte je Pfad und 1 PiB logische Dateibytes. Eine 3.000-Einträge-Fixture mit stark expandierenden escaped Kontrollnamen überschreitet tatsächlich das 64-MiB-Kodierbudget und liefert ausschließlich einen Fehler, keine Teilantwort.

Roundtrip aller ursprünglichen Seiten einschließlich Unicode/Literalnamen, leer/verschachtelt und Symlink; defensive Kopien und acht parallele Leser bestanden. Go-Gesamttests und Vet bestanden, restic-Race 11,809 s; Windows/amd64 und macOS/arm64 Cross-Builds bestanden. Neuer CI-Fuzztarget `FuzzCatalogDisplay`: zehn Sekunden mit zwei Workern, 125.727 Ausführungen, PASS 10,066 s. Bestehender `FuzzRestoreDirectory` nach Umstellung ebenfalls bestanden: 8.926 Ausführungen, PASS 10,023 s. Ausführungszahlen sind Laufbeobachtungen, keine Abdeckungs-/Betriebsfreigabe.

Dieser Schritt führt noch keine Dateiablage, Secrets, nativen Prozesse oder öffentliche Route ein. Ein formal korrektes Payload ist kein authentischer Point-/Ergebnisbeleg. Native Execute-/Inspect-/Ergebnis-/Recoveryintegration, beleggebundenes berechtigtes Lesen, Cacheanzahl/-alter/Retention und Dateibaum-UI bleiben Pflicht. Keine weitere Paket-/v1-Freigabe.
