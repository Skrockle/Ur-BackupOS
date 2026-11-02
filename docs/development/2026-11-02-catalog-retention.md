# Begrenzte physische Katalogretention mit Wiederanlauf

2. November 2026, #17/#14/#19. [Entscheidung und Sicherheitsprüfung](../architecture/2026-11-02-catalog-retention.md). Erweiterung des vorhandenen privaten CatalogJobs-Owners; kein neuer Controller, keine neue öffentliche Route und keine Backuplöschung.

## Verhalten

Nach 24 Stunden kann ausschließlich bereinigtes privates Payload endgültiger Catalogjobs entfernt werden. Erlaubt sind exakt bestätigte Erfolge oder protokolliert abwesende beendete Versuche eines endgültigen Jobs. Aktive, queued oder reconciling Vorgänge und unbekannte Ausgänge bleiben erhalten. Unveränderlicher Request und Result bleiben immer bestehen.

Ein vollständiger privater Ablaufbeleg bindet Request-/Result-/Payloaddigest, Bytelänge, den Digest des endgültigen State-/Execution-/Referenztupels, feste Ablaufzeit, Entscheidungszeit und festen Dienstakteur local-admin. Bei unpubliziertem, protokolliert abwesendem Versuch wird vor jeder neuen Ablaufentscheidung dessen vollständiges bereinigtes Payload geprüft und sein tatsächlicher Fingerprint erfasst. Keine fremden Daten als Cache übernehmen.

Stagingbundle retiring vollständig schreiben, innerhalb des gehaltenen Roots nach retired umbenennen und Elternroot synchronisieren. Erst danach dürfen exakt catalog.json, .complete und anschließend der leere Payloadroot entfernt werden. Keine allgemeine rekursive Entfernung, keine Symlink-/Hardlinkübernahme und keine Entfernung von Request/Result/Ablaufbeleg. Ein vollständiger Ablaufbeleg macht Daten dauerhaft unlesbar, unabhängig von späterem Zeitrücksprung. Er ist lokaler Audit-/Diagnosebeleg, keine Unveränderbarkeit gegen Root.

Startup setzt vollständiges Staging und bekannte Teilentfernungen fort. Unvollständiges Staging ohne Complete-Marker darf ausschließlich nach erneutem State-/Bindingabgleich und Prüfung des vollständigen unberührten Payloads bereinigt werden; daraus wird kein Löschgrant. Beschädigte vollständige Belege, fremde Namen/Links, falsche Referenzen oder widersprüchliche Zustände sperren den Owner. Alle Catalogjournalzugriffe sind mit demselben Adaptermutex serialisiert; Leser sehen gültige Daten oder nicht mehr verfügbare Daten, keinen Zwischenzustand.

Die interne Operation SweepExpiredCatalogs erhält Zeit ausschließlich vom vertrauenswürdigen Serverclockowner, nie aus Netzwerkdaten. Produktive Aufrufe verwenden time.Now().UTC() im Startup und vor dem nächsten Catalogauftrag; kein zusätzlicher Host-Wake. Bereits fertig bereinigte Historie wird im normalen Sweep übersprungen; vollständige Recoveryinventur bleibt bestehen. Physische Reste zählen bis zur bestätigten Bereinigung weiter gegen 32 Payloads/256 MiB, maximal 64 MiB je Payload.

## Nachweise

Go-Gesamttests und Vet bestanden. Gemeinsames restic-Paket unter Race **17,489 s** bestanden. Windows/amd64 und macOS/arm64 Builds sowie Windows-Testkompilierung getrennt geprüft; keine native Windows-Backendfreigabe daraus.

Komponentenproben mit privaten synthetischen Dateisystemfixtures:

- Exacte Bindung, frische/abgelaufene Grenze, Feld-/Actor-/Refänderung, fremde Datei, Symlink/Hardlink, erhaltene Abschlussbelege und idempotente Bereinigung.
- Eigener Testprozess nach unvollständigem Staging, vollständigem Staging, Umbenennung, erstem Unlink, zweitem Unlink sowie Rootentfernung unmittelbar beendet. Danach dieselben produktiven Resume-/Purgefunktionen verwendet. Unvollständiges Staging erhält das Originalpayload; veröffentlichter Ablaufbeleg erlaubt ausschließlich bekannte konsistente Reste. Prozessverlustproben sind keine physische Stromausfall-/Speicherhardwareabnahme.
- Neuer strenger Fuzztarget FuzzCatalogRetirement am gemeinsamen make fuzz/CI-Owner: **471 Ausführungen**, PASS **11,010 s**. Laufzahlen sind keine Vollständigkeits-/Sicherheitsfreigabe.

Tatsächliche native Linux/amd64-Proben auf Rocky10, nur ausdrücklich opt-in und mit unveränderten gepinnten Engine-/Helperbinaries:

- Vollständiger nativer Katalog ohne Original am ursprünglichen Pfad. Vor Ablaufgrenze keine Entfernung, an der Grenze tatsächliche Cacheentfernung mit vier parallelen Lesern. Encrypted Backup-Point sowie Request und Result bytegleich. Dauerhafter Ablaufbeleg verhindert erneutes Lesen bei anschließend früherer tatsächlicher Uhrzeit. Zeitgrenze wird über den internen Clockparameter simuliert; Hostzeit bleibt unverändert, kein echter 24-Stunden-Dauerlauf behauptet.
- Drei gültige Teildelete-Zustände nachgebildet: vollständiger Payloadrest, nur Marker, leerer Root. Tatsächliche Adapter-Neuöffnung/Recovery setzt Bereinigung fort; alter Katalog bleibt auch nach Zeitrücksprung gesperrt. Anschließend frischer nativer Reload erfolgreich, kein Restoreziel und kein neuer Backup-Point.
- Fremder Cachemember führt zur Sperre, während Originalpayload und fremde Datei erhalten bleiben.
- Drei tatsächliche native Leseversuche vor Storeerfolg unterbrochen, anschließend protokollierte Abwesenheit/Retry bis endgültig failed. Nichtendgültige Daten bleiben trotz vorgespulter Wartungszeit erhalten. Erst nach endgültigem Ausgang werden die drei alten Payloads entfernt, während Request/Result/Ablaufbelege und Wiederanlauf erhalten bleiben.

Finale vollständige Native-Katalogmatrix einschließlich vorheriger Authentifizierungs-/Manipulations-/Claimverlustfälle und neuer Retention unter Race: **PASS 193,668 s**. Die unabhängige 264-Einträge-Quellmetadatenprüfung vor/nach Neustart bleibt enthalten. Keine Produktionsdaten, fremden Schlüssel, Hostgeräte, Cloudziele oder Poweraktionen.

## Plattform-CI und offene Freigaben

Der vorherige native Commit 0a24744 hatte einen Windows-Fixturefehler, keine bestandene Gesamt-CI. Korrektur ac1849dd3a77bedeb93a6b3dcea5791c133bdcca begrenzt private native FS-Fixtures auf ihre bestehende Supported-Grenze und prüft auf anderen Systemen explizite Verweigerung ohne Zielanlage. [CI 41426563884](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41426563884) terminal erfolgreich, alle acht Jobs. Produktprüfungen unverändert; Codec-/Scope-/Zeitproben bleiben plattformübergreifend aktiv. Retentioncommit benötigt seine eigene CI.

Noch erforderlich: aktueller Serverprofil-/Publictransportanschluss, berechtigtes öffentliches Status-/Seitenlesen und die tatsächliche gemeinsame DE-/EN-Dateibaumoberfläche samt Browser-/Accessibility-/Fehlerproben. Physische zeitbasierte Bereinigung erfolgt bei Startup/nächstem Catalogauftrag; keine unabhängige Hintergrund-Wakeplanung daraus. Weitere Last-/Scale-/Plattform-/ACL-/Volume-/Betriebs-/Labor-VM-Abnahmen bleiben offen. Keine zusätzliche Arbeitspaket- oder v1-Freigabe.
