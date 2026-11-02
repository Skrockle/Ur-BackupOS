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
