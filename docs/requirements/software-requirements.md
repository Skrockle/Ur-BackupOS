# Softwareanforderungen und Abnahme

Stand: 26. Oktober 2026. Dieser Katalog macht die bereits besprochene Architektur für Implementierung und Review prüfbar. Grundlage ist das [technische Gesamtkonzept](../superpowers/specs/2026-10-25-ur-backupos-technical-concept.md) mit den Nutzeranforderungen A01–A19 und den Abnahmen T01–T18. [Sicherheitsanforderungen](../security/security-requirements.md) gelten zusätzlich für alle Bereiche und jede Architekturentscheidung.

## Verbindlichkeit und Nachweisstufen

`REQ-*` benennt Produkt-/Qualitätsanforderungen, `SEC-*` Sicherheitsregeln. IDs bleiben stabil und werden in Teilplänen, Änderungen, Tests und Freigabeberichten referenziert. Die A-/T-Zuordnung verbindet diesen Katalog mit dem Gesamtkonzept. Zahlen aus dem Konzept sind zunächst explizite Entwicklungsbudgets bzw. änderbare Einrichtungswerte; sie sind keine bereits gemessenen Leistungs- oder RPO/RTO-Garantien.

| Nachweisstufe | Bedeutung |
| --- | --- |
| Festgelegt | Dokumentierte Anforderung/Entscheidung, noch kein Funktionsnachweis. |
| Im Modell geprüft | Reine Logik/Unit-Tests; keine realen Quellen, Datenträger oder Backenddienste nachgewiesen. |
| Integriert geprüft | Konkrete Version/Plattform mit echtem Backend und benannten Fehler-/Restoretests geprüft. |
| Für Umfang freigegeben | Relevante Sicherheits-, Ausfall-, Wartungs- und Restoreabnahmen bestanden; Versions-/Hardware-/Betriebsgrenzen veröffentlicht. |

Aktueller Stand: M0a hat Teilaspekte von Clientqualifikation, Kapazitätsplanung und Archivabhängigkeiten **im Modell geprüft**. Der [M0a-Nachweis](../superpowers/plans/2026-10-25-m0a-progress.md) beschreibt die Grenzen. Keine folgende Zeile ist dadurch insgesamt produktiv freigegeben. Eine spätere Abnahme erfasst ID, Version/Umgebung, Testverfahren, Ergebnis, Belegpfad und offene Einschränkungen.

## Architektur und Wartbarkeit

| ID | Muss-Anforderung | Abnahmekriterium / Bezug |
| --- | --- | --- |
| REQ-ARCH-001 | Rocky-basierte Appliance mit nativen Systemdiensten und restic/rest-server für v1; keine zusätzliche Debian-VM und keine PBS-Serverkomponenten. Proxmox folgt nach v1 ausschließlich als Clientteil. | Native Paket-/Dienst-/Mount-/SELinux-/Wiederanlauftests für den v1-Umfang. Keine PBS-Installation, Datastores, Syncs oder Rocky-Portierung als v1-Voraussetzung. A01/A12, T12; spätere T05 separat. |
| REQ-ARCH-002 | Zusammenhängende gemeinsame Go-Codebasis in einem Repository und zunächst einem Modul für alle eigenen Dienste, Agenten, Helper, Adapter und Wartungslogik; gemeinsame Fachmodelle, Zustände, Validierung, Sicherheitsregeln und versionierte APIs. | [Sprachregel](../architecture/2026-10-25-language-policy.md) einhalten; Wiederverwendung in Controller, Clients, CLI und UI sowie gemeinsame Integrations-/Releaseprüfungen nachweisen. Keine kopierte Fachlogik oder eigenständigen Teilprodukte pro Plattform/Backend; Rechte- und Prozessgrenzen beibehalten. Plattformadapter und begründete Ausnahmen prüfen; vier Zielplattformen bauen und separat qualifizieren. A13/A15/A16, T12/T16. |
| REQ-ARCH-003 | Jede Architekturänderung enthält eine Sicherheitsbewertung; keine eigene Backup-/Krypto-/Dedupengine oder PBS-Protokollkopie. | Entscheidung nach Vorlage mit SEC-001–SEC-003 und konkret begrenzten Restrisiken; native Backend-/Restoretests. A10/A13/A17, T10/T15. |

## Gemeinsame Oberfläche und Rechte

| ID | Muss-Anforderung | Abnahmekriterium / Bezug |
| --- | --- | --- |
| REQ-UI-001 | Ein gemeinsames UI für Speicher, Netzwerk, System, Quellen, Sicherung, Archive, Restore und Updates; Go-Templates und gemeinsame HTML-/CSS-Komponenten. | Ganze Standardabläufe ohne Cockpit-/PBS-/Unraid-Verwaltungswechsel; konsistente Navigation, Komponenten und Zustände. A02/A03/A16, T14. |
| REQ-UI-002 | Administrator, Backupoperator und Prüfer mit serverseitig durchgesetzten Rechten; sensible Aktionen mit konkreter Vorschau. | Rollen-/Objektzugriffe über UI und direkte API testen; Überschreiben/Speicheränderung nur mit passender Berechtigung. A02/A10, T10/T14. |
| REQ-UI-003 | Fehler, Teilabschluss, fehlende Voraussetzungen und Wiederaufnahme sichtbar; Tastaturbedienung und verständliche Statusanzeigen. | Lokales Backup, externe Kopie, Inhaltsprüfung und letzter praktischer Restore separat anzeigen. Leere/laufende/unterbrochene Zustände und Bedienbarkeit im Browser testen. A02/A08, T14. |
| REQ-UI-004 | Alle Produktabläufe sind gleichwertig auf Deutsch und Englisch verfügbar: Navigation, Status, Fehler, Formulare, Hilfe, Bedienhilfen und localegerechte Zahlen-/Datumsdarstellung; Maschinenkennungen bleiben stabil. | Katalogvollständigkeit und Browserabläufe in beiden Sprachen. |
| REQ-UI-005 | Dunkles, helles und systemabhängiges Farbprofil mit komplementären Akzenten, ausreichendem Kontrast und gleicher Bedienbarkeit. Fehlende Messwerte dürfen keinen Erfolg suggerieren. | Browser-, Tastatur-, Kontrast- und schmale Ansichtsprüfung in beiden Themes. |

## Datenerhalt, Aufträge und Speicher

| ID | Muss-Anforderung | Abnahmekriterium / Bezug |
| --- | --- | --- |
| REQ-JOB-001 | Persistente Zustandsmaschine mit eindeutigen Aufträgen, Backendabschluss, Leases, Locks und Abhängigkeiten. | Abbruch/doppelte Zustellung/Neustart vor und nach Commit testen; unbekannten Ausgang abgleichen, keine falschen Erfolge. A05/A10, T02/T09/T12. |
| REQ-JOB-002 | Konsistenzoperationen haben lokale Watchdogs und begrenzte Fristen; verlorene Controllerverbindung lässt kein dauerhaft eingefrorenes Quellsystem zurück. | Standard-Freezegrenze 30 Sekunden, Abbruch-/Thaw-/Wiederanlauftests; Teilkonsistenz sichtbar. A04/A13, T02/T06/T07. |
| REQ-JOB-003 | Mehrere Backuppläne in dauerhaftem Pool mit gemeinsamem Startfenster und lastabhängiger, begrenzter Parallelität bündeln. | Frische CPU/RAM/I/O/Netzwerte; atomare Claims, Ressourcenlocks, Anlaufpause, DST/Wiederanlauf, kein Abbruch laufender Sicherung am Fensterende, sichtbarer Rückstau. |
| REQ-STOR-001 | Zwei beliebige physische Datenplattenausfälle tolerieren; die Schutzschicht ist ein Erasure-Set (EC:2) über mindestens vier distinct physical devices statt einer RAID6-Gruppe (Abweichung 14.11.2026, RustFS-Entscheidung: Heal ersetzt den Array-Rebuild; JBOD statt Hardware-RAID). Abweichung 30.12.2026 (Auftrag des Projektinhabers, [Aufteilung](../architecture/2026-12-30-pool-geometry.md)): Pools ab drei Platten; mit EC:1 übersteht eine Gruppe nur einen Ausfall, das ist bei drei Platten unvermeidlich und sonst nie die Empfehlung. | Physische Identitäten/Aliase und Kapazitätsstufen prüfen; anschließend reale isolierte Zwei-Platten-Ausfall-/Restoretests. M0a beweist nur die Planung; der EC:2-Limitfall (Heal aus exakt 6 Drives) ist am 14.11.2026 im Labor nachgewiesen. A09, T01/T02. |
| REQ-STOR-002 | Gemischte Größen, Parität, Reserven, Header/Alignment und reale Kapazität nachvollziehbar ausweisen; keine ungeschützten Reste als Nutzkapazität. | Vorhersage gegen angelegten Testpool prüfen; M0a-Vorschau maximal 128 Platten/256 Byte Kennung ist keine Hardwarefreigabe. A09, T01. |
| REQ-STOR-003 | Poolausbau zunächst durch zusätzliche vollständige Gruppen; keine automatische Produktiv-Reshape-/Shrinkfunktion. | Wiederanlauf/Abbruch und Kapazitätsanzeige testen; neue Gruppen verändern bestehende Backups nicht. Wartungssnapshots bleiben begrenzt und gelten nicht als Backup. A09/A13, T01/T12. |
| REQ-STOR-004 | Daten-, Thin-Metadaten-, Dateisystem- und Spoolreserven getrennt überwachen; unbeschränkte Überprovisionierung ausschließen. | Konzeptstartwerte 70/80/90 % plus nachgewiesene Schreibreserve qualifizieren; vor Vollstand kontrolliert blockieren/abbrechen, keine Schutzfristen aufheben. A09/A12, T02/T03. |

## Verschlüsselung und Datenreduktion

| ID | Muss-Anforderung | Abnahmekriterium / Bezug |
| --- | --- | --- |
| REQ-DATA-001 | TLS beim Transport, LUKS2 für interne/USB-Ablage und native Inhaltsverschlüsselung für alle Backup-/Archivziele. | Mit falschem/fehlendem Schlüssel kein Klartextrestore, mit korrektem Schlüssel identische Daten restaurieren. A10, T15; SEC-004/SEC-009/SEC-010. |
| REQ-DATA-002 | Native Deduplizierung und Kompression vor Übertragung fehlender Inhalte; kleine und große Daten qualifizieren. | Wiederholung und Teiländerung mit Quellreads, Netzwerkbytes und zusätzlicher Belegung messen; komprimierbare und bereits komprimierte Testdaten restaurieren. A05/A06, T04/T15. |
| REQ-DATA-003 | Dedupbereich und Schlüsselkontext explizit: restic pro Repository/Host. | Kein unbelegtes Cross-Host-/Cross-Key-Dedupversprechen; Isolation und Einsparung getrennt prüfen/anzeigen. A06/A10, T10/T15. |

## Clients und Quellen

| ID | Muss-Anforderung | Abnahmekriterium / Bezug |
| --- | --- | --- |
| REQ-CLIENT-001 | Erweiterbares plattformneutrales Protokoll; gemeldete Fähigkeiten und serverseitige Qualifikation getrennt. | Unfreigegebene/unbekannte/inkompatible Clients blockieren; fehlende Konsistenz-/Zugriffsrechte präzise melden. Pflichtfähigkeiten umfassen Verschlüsselung, Dedup und Kompression. A04/A15, T04/T10/T16. |
| REQ-CLIENT-002 | Linux- und Windows-Dateibackup mit qualifiziertem Konsistenz-/Metadatenprofil. | VSS bzw. passende Snapshotverfahren, ACLs/xattrs, Hardlinks, lange Pfade und Quelländerungen im echten Restore prüfen. Live-Dateiprofil nur ausdrücklich und ohne transaktionale Zusage. A04/A05, T04. |
| REQ-CLIENT-003 | Späterer nativer Mac-Dateiclient für Apple Silicon und Intel auf gemeinsamem Go-Kern. | Signiertes/notarisiertes Paket, Dienstintegration, Full Disk Access, APFS-/Metadaten-/Unicode-/iCloud-Platzhaltertests und Restore. Kein bootfähiges Mac-Systemimage durch Dateibackup behaupten. A15/A16, T16. |
| REQ-CLIENT-004 | Physischer Windows-Komplettrestore bleibt spätere optionale Erweiterung. | Eigener Adapter-/Rettungsmedien-/Ersatzhardwareplan und vollständiger Bare-Metal-Test vor Zusage. A14. |
| REQ-QNAP-001 | QNAP-NAS mit QTS und QuTS hero als verbindliche Sicherungsquellen im gemeinsamen Go-Quell-/Jobmodell und UI unterstützen; eigene dünne QPKG-App mit gemeinsamem Go-Agenten und nativem restic. Freigaben auswählbar, inkrementelle Sicherung mit Verschlüsselung, Dedup und Kompression. | Modell, CPU, Firmware, Paketvertrauen/-lebenszyklus, Minimalrechte und Werkzeugversionen einzeln qualifizieren; Erst-/Folgesicherung, Teiländerung und isolierter Restore mit Inhaltsvergleich. Quellreads und Repositoryübertragung getrennt messen. A19, T18/T15. |
| REQ-QNAP-002 | Konsistenz- und Metadatenprofil je QNAP-Quelle erfassen; nachgewiesenen Snapshot eindeutig binden, Live-Dateiprofil nur explizit wählen. | Snapshot fehlt/verschwindet, Freigabe unlesbar, NAS-Neustart, Linkverlust und Quellenwechsel ergeben keinen falschen Erfolg. ACLs, Eigentümer/SIDs, xattrs, Zeitstempel, Unicode, Hardlinks und Symlinks im tatsächlich nutzbaren Pfad prüfen; nicht verfügbare erforderliche Metadaten blockieren die Profilfreigabe. Snapshot allein beweist keine Anwendungskonsistenz. A19, T18; SEC-011/012/017/020. |
| REQ-QNAP-003 | QNAP-Daten auf neue isolierte Ziele einschließlich eines qualifizierten Ersatz-NAS restaurieren; USB-/S3-Archive bleiben ohne ursprüngliches NAS nutzbar. | Inhalte und erforderliche Metadaten einschließlich Identitätszuordnung nachweisen; Quelllesekonto getrennt vom nur ausdrücklich eingesetzten Restore-Schreibkonto. NAS-Systemkonfiguration, Apps, VMs, iSCSI-LUNs und Bare-Metal-Recovery benötigen eigene Adapter-/Recoveryqualifikation; Dateibackup darf diese nicht als abgedeckt anzeigen. A19, T18/T08/T10. |
| REQ-PVE-001 | Nach v1 ausschließlich Proxmox-Clientintegration; v1 enthält keine PVE-/PBS-Komponenten. Kein PBS-Server auf der Appliance. | Vor späterer Implementierung konkreten Clientumfang, Gegenstelle, Identitäten und Wiederherstellung festlegen und nativ prüfen. Frühere PBS-Server-/Containerabnahmen sind ersetzt, kein v1-Blocker. A04/A05, T05. |
| REQ-UNRAID-001 | Dünnes Unraid-Plugin, nativer Go-Agent/Helper und kontrollierte temporäre Toolcontainer; persistenter Zustand außerhalb RAM-Root/Schreiblast auf Flash. | Boot vor Poolverfügbarkeit, Mountprüfung, Installation/Update/Entfernung und lokaler Rückfall testen; kein allgemeiner Docker-/libvirt-Rootsocket als Standardgrenze. A04/A13/A16, T06/T10/T12. |
| REQ-UNRAID-002 | VM-Basis plus konsistente Inkremente mit Checkpoint-/Bitmapbezug und vollständigen benötigten VM-Metadaten. | Basis/Chain/UEFI/NVRAM/vTPM restaurieren und booten; Bitmapverlust fordert neue Basis. qcow2-Pfad separat qualifizieren, kein implizites Passthroughbackup. A04/A05, T06. |
| REQ-APP-001 | Docker-Anwendungen umfassen Konfiguration, Images/Digests, Netzwerke, Volumes/Bind-Mounts und passende Anwendungskonsistenz. | Wiederherstellung in neue Volumes/deaktivierte Definition; Anwendungsprüfung. DB-/Dateizustände nur bei koordinierter Transaktion als gemeinsam konsistent ausweisen. A04, T04/T07. |
| REQ-DB-001 | PostgreSQL mit Basis/WAL, MariaDB mit Basis/Inkrementen/Binlogs, MySQL mit konsistenter Basis/Binlogs; passende native Werkzeuge. | Je freigegebener Version realer PITR mit SQL-/Anwendungsprüfung; Timeline/LSN/GTID und Grenzen beachten. Versionen im Konzept sind Testumfang, keine Freigabe. A04/A05, T07. |
| REQ-DB-002 | Lückenlose Logketten, begrenzter Spool und sichere externe Bestätigung vor quellseitiger Freigabe benötigter Logs. | Logverlust, volles Ziel, verzögerte Kopie und verfrühte Loglöschung prüfen; Lücken blockieren betreffende Zielzeiten. Neue Basis planbar, kein täglicher Dump als alleiniger Regelbetrieb. A04/A05/A10, T07/T09. |

## USB-/S3-Archive und Retention

| ID | Muss-Anforderung | Abnahmekriterium / Bezug |
| --- | --- | --- |
| REQ-ARCHIVE-001 | Separate native Zielrepositories/-datastores mit eigener Retention; vollständige Wiederherstellungsabhängigkeiten mitnehmen. | USB A, USB B und S3 einzeln ohne Primärrepository/ursprüngliche SQLite-Datenbank restaurieren. restic-Zielschlüssel separat führen. A08/A10, T08/T15. |
| REQ-ARCHIVE-002 | USB nach physischer/Dateisystem-/Repositoryidentität registrieren; echtes Mount prüfen; kontrolliert entnehmen. | Fehlendes/falsches Medium blockiert; Abzug/Wiederkehr, Backendende, Flush/Unmount/LUKS-Schließen testen. Eine Rotationsplatte benötigt die andere nicht zum Restore. A08, T08/T09. |
| REQ-ARCHIVE-003 | S3-Rechteprofil für den nativen restic-Archivpfad, sofort lesbare aktive Speicherklasse und getrennte Wartungsrechte. | Anbieterfähigkeiten, Ausfall/Retry, Restore und Zugangstrennung prüfen. Keine Objektalter-Löschung aktiver Chunks oder ungeprüfte Glacier-Umlagerung. Kein PBS-Cache-/Serverpfad in v1. A08/A10, T08/T09/T10. |
| REQ-ARCHIVE-004 | Quelllöschungen nicht automatisch ins Archiv spiegeln; Kopierverzug und Schutzgründe sichtbar halten. | Quelllöschungen nicht spiegeln; fehlende Medien/Pins und gefährdete Reserven testen. A08/A10, T08/T09. |
| REQ-ARCHIVE-005 | Optionaler WORM-Modus nur mit eigenständigen abgeschlossenen Generationen, fixiertem Objektversionsinventar und geprüfter Schutzfrist. | SEC-015 und T13 vollständig je Engine bestehen; partielle Versiegelung nicht als geschützt melden. Aktiviertes Versioning allein genügt nicht. A08/A10, T13. |
| REQ-RET-001 | Retention mit Aufbewahrungsgründen, abhängigen Basen/Inkrementen/Logs und frühestem Löschzeitpunkt; native Prune-/GC-Ausführung. | Zyklen, fehlende Eltern, geschützte Kinder, unterschiedliche Zielpolicies und Konkurrenz zu Restore/Kopie testen. Alte Verwaltungsstände dürfen nichts voreilig löschen. A08/A10, T09. |

## Restore, Integrität und Selbstsicherung

| ID | Muss-Anforderung | Abnahmekriterium / Bezug |
| --- | --- | --- |
| REQ-RESTORE-001 | Restore in neue isolierte Ziele; Inhalt und Metadaten bzw. VM-/Anwendungsfunktion prüfen. | Nachweise je Quelltyp und Backend; keine automatische Ausführung fremder Hooks/Identitäten. Überschreiben separat autorisieren. A04/A08/A10, T04–T08/T10. |
| REQ-RESTORE-002 | Strukturprüfung, Inhaltsprüfung und praktischer Restore sind getrennte Prüfungen mit sichtbarem Alter/Rückstand. | Beschädigte Daten werden erkannt; überfällige Zyklen sichtbar. Tägliche/wöchentliche/monatliche Konzeptintervalle gegen reale Wartungsfenster qualifizieren. A10, T08/T09/T15. |
| REQ-SELF-001 | SQLite auf lokalem XFS mit WAL/FULL; konsistentes Online-Backup und verschlüsseltes Selbstsicherungsbundle. | Integritäts-/Stromausfall-/Updateabbruchtests; keine einfache Kopie laufender `.db`. Startwert im aktiven Betrieb alle 15 Minuten sowie nach relevanten Änderungen/vor Updates; vor qualifiziertem Schlafübergang letzter aktueller Änderungsstand unabhängig bestätigt. A10/A13, T02/T12. |
| REQ-SELF-002 | Rettungsmedium und externes Recoverybundle erlauben Wiederaufbau ohne alte Appliance; Schlüsselbootstrap unabhängig von gesperrter Verwaltung. | Verlust von Boot-/Dienstebereich und ursprünglicher SQLite testen; reale Backendpunkte nach Entsperrung neu abgleichen, alte Leases nicht übernehmen. A10/A11/A13, T08/T12. |

## Netzwerk, Leistung und Leerlauf

| ID | Muss-Anforderung | Abnahmekriterium / Bezug |
| --- | --- | --- |
| REQ-NET-001 | 2,5-/10-Gbit-Einzelport, optional LACP/Active-Backup, VLAN; ein Host-Netzverwalter und sicherer Änderungsrückfall. | Switch-/Bondfähigkeit, Linkausfall und 120-Sekunden-Bestätigungsfenster mit automatischem Rückfall testen; lokaler Konsolenweg. Jumbo Frames nur nach Ende-zu-Ende-Test. A07, T11. |
| REQ-NET-002 | Begrenzte Parallelübertragung und Poolworker mit Restorepriorität; LACP-Leistung tatsächlich messen. | Einzel-/Mehrverbindung und Ein-/Ausgangsverteilung prüfen. HTTP/2-Streams nicht als unabhängige TCP-Flüsse zählen; ein Flow verspricht keine Bündelbandbreite. restic startet mit vier zu qualifizierenden Backendverbindungen. A05/A07, T03/T11. |
| REQ-PERF-001 | Quelllesen, Scanzeit, logische Bytes, Wiederverwendung, Netzbytes und zusätzliche Belegung getrennt messen; kleine Dateien und Restore separat bewerten. | Reproduzierbarer gemischter Datensatz mit Dateien/s, Latenz, CPU/RAM und Abschlusszeit; unbekannte Werte nicht als Messung ausgeben. A05/A06/A07, T03/T04/T15. |
| REQ-PERF-002 | Niedrige Leerlauflast; Tools/Testdienste bedarfsgesteuert. Kein PBS-Dienst im v1-Umfang. | Budgets aus Konzept §3.2 messen: Kerndienste bis 512 MiB, Unraid-Agent/Helper bis 64 MiB; Zusatzdienste unter 1 % eines Kerns über zehn Minuten ohne UI-Sitzung. A12, T03. |

## Elektrischer Verbrauch und automatischer Schlafbetrieb

Nutzerpriorität vom 28. Oktober 2026; [Energieentscheidung](../architecture/2026-10-28-energy-policy.md), AP18/#28. Niedrige CPU-/RAM-Last ist kein Nachweis niedriger Wattaufnahme.

| ID | Muss-Anforderung | Abnahmekriterium / Bezug |
| --- | --- | --- |
| REQ-POWER-001 | Elektrische Leistungsaufnahme und Energiebedarf des gesamten Servers im Arbeits-, Leerlauf-, Suspend- und Auszustand erfassen. | Extern gemessene W/Wh einschließlich Laufwerken/NIC/HBA, Start-/Wakekosten und repräsentativer Tageslast; keine behauptete Einsparung aus Modell-/CPUdaten. |
| REQ-POWER-002 | Explizit aktivierbarer autonomer Suspend-/Ausschaltbetrieb zwischen Arbeitsfenstern, standardmäßig deaktiviert. | Neue Arbeit atomar sperren, aktive/unklare/fällige Jobs, Locks, Restore/Update, Poolwartung, Recovery und Admininhibitoren berücksichtigen. Unbekannt bleibt an; getrennte Hostqualifikation je Profil. |
| REQ-POWER-003 | Rechtzeitiges verifiziertes Aufwecken vor frühestem Backup-/Archiv-/Prüf-/Wartungs-/RPOtermin mit Startreserve und maximaler Offlinezeit. | RTC/externer Wakeweg setzen und zurücklesen; DST, Uhrkorrektur, neue Termine, zu kurzes Fenster und Weckerfehler prüfen. Ein laufender systemd-Timer ist kein allgemeiner S5-Einschalter. |
| REQ-POWER-004 | Vor Schlafen dauerhaft bestätigte Zustands-/Auditkopie, nach Resume/Boot vollständiger Abgleich einschließlich Zeit, Schlüsseln, Pool, Netz und nativen Operationen. | Fehlende LUKS-/Vault-/Netzquelle blockiert, keine Klartextablage als Ersatz. Hibernate nur nach eigener verschlüsselter Resumequalifikation. Kein Lease-/Lockfreigeben allein wegen Schlaf/Wakeup. |
| REQ-POWER-005 | Kontrollierte On-demand-Anforderung und Rettungszugang; geplante Offlinezeit im unabhängigen Monitoring sichtbar und befristet. | Agent-/Benutzerauftrag weckt über qualifizierten externen Weg oder meldet explizit spätere Verfügbarkeit. Wake ist keine Authentisierung; verspätetes/fehlendes Aufwachen alarmiert, RPO-Alarme bleiben wirksam. |
| REQ-POWER-006 | Jobpools bündeln Arbeit zur Verkürzung aktiver Serverzeiten; nächste Startfenster in Wakeplanung berücksichtigen. | Zurückgestellte und sofort fällige Arbeit unterscheiden; verpasste Fenster/unklare Zustände sperren Schlafen. Tatsächliche W/Wh-Wirkung mit realen Backends messen. |

## Monitoring mit Prometheus

| ID | Muss-Anforderung | Abnahmekriterium / Bezug |
| --- | --- | --- |
| REQ-MON-001 | Offizieller Node Exporter als unabhängiger unprivilegierter Hostdienst für CPU/RAM, I/O, Dateisysteme, md-RAID und Netzwerk/Bonding; eigene Go-Fachmetriken für Backups/Archive/Restore. | Echte Prometheus-Scrapes und Wertevergleich auf Rocky; Hostexporter bei Controllerausfall weiter erreichbar. Collectorumfang und Rechte qualifizieren. A07/A12/A18, T03/T11/T17. |
| REQ-MON-002 | Ausschließlich lesender, per mTLS und Managementnetz geschützter Zugang; getrennte Monitoringidentität und begrenzte Label-/Objektmengen. | Falsche/fehlende Identität ablehnen; keine Secrets/Pfade/Job-IDs, Schreibaktionen oder frei wählbaren Probezielparameter. Last-/Kardinalitätsgrenzen testen. A10/A17/A18, T10/T17; SEC-022. |
| REQ-MON-003 | Persistente fachliche Erfolgs-/Recoveryzeitpunkte, externe Kopien und Restore-/Inhaltsprüfungen getrennt exportieren. Frische/Quelle und fehlende Daten explizit behandeln. | Neustart, ungültiger/veralteter Snapshot, nie erfolgreicher Punkt und entfernte Objekte erzeugen keine falsche grüne Aussage; RPO aus dem verfügbaren Quell-Konsistenzzeitpunkt berechnen. A08/A10/A18, T08/T12/T17. |
| REQ-MON-004 | Versionierte Scrape-/Alertregeln für Erreichbarkeit, Frische, RPO, Archivverzug, Prüfalter, RAID, Reserve und Bondausfall; externer Prometheus/Alertmanager, optional Grafana. | `promtool`-Prüfung und echte ausgelöste/behobene Alarme einschließlich fehlender Serien; Offline-USB-Fristen berücksichtigen. Monitoringausfall blockiert keine Backups/Restores. A02/A07/A12/A18, T03/T11/T14/T17. |
| REQ-MON-005 | Monitoringdienste, Pakete, Zertifikate und Ressourcenverbrauch gehören zum gemeinsamen Release-/Wartungsmodell; keine separate Pflichtlaufzeit für Prometheus/Grafana auf der Appliance. | Node Exporter in Kerndienstbudget messen, sichere Konfiguration/Rotation/Rückfall testen; [Monitoringentscheidung](../architecture/2026-10-25-prometheus-monitoring.md) und T17 erfüllen. A12/A13/A16/A18, T03/T12/T17. |

## Pakete, Updates und Betriebsfreigabe

| ID | Muss-Anforderung | Abnahmekriterium / Bezug |
| --- | --- | --- |
| REQ-OPS-001 | Signiertes gemeinsames Produktrelease mit Toolchain-/Paket-/Image-/Agent-/Pluginversionen und API-/Schemaspannen. | Offline installierbare vorherige kompatible Pakete, Signatur-/Digestprüfung, Build-/Abhängigkeitsnachweise und Quellversionsmatrix. A13/A16, T12; SEC-018. |
| REQ-OPS-002 | Geordnete Updates mit Drain, Zustandsbackup, Migration, Wiederanlauf und geprüfter Rückfallstrategie. | Strom-/Netzabbruch je Phase, alte/inkompatible Agenten und Schema-/Formatwechsel testen; kein autonomes Update einzelner Dienste am Manifest vorbei. A13, T02/T12. |
| REQ-OPS-003 | Begrenzte bereinigte Logs, Audit und sichtbare RPO-/RTO-/Archivverzugsinformationen. | Erfolgreichen nutzbaren Zeitpunkt statt Jobstart melden; Restorezeit messen, Zeitzonen-/Zeitumstellung testen; keine Secrets exportieren. A02/A10/A13, T10/T12/T14. |
| REQ-OPS-004 | Freigabe nur für dokumentierte Kombinationen aus Quellen, Versionen, Zielen, Rechten und Hardware; Anleitung für Installation, Update und Notfallrestore gehört zum Release. | Betroffene A-/T-/REQ-/SEC-Nachweise bestanden und belegbar; verbleibende Grenzen nennen. Fehlende Umgebung oder Cross-Build ersetzen keinen Restore-/Ausfalltest. A01–A19, T01–T18; Proxmox/T05 nach v1. |

## Arbeitsvertrag für neue Komponenten

Neue Adapter oder Clients übernehmen gemeinsame Protokolle, Fehler-/Jobzustände, Sicherheitsregeln, Releasewege und UI-Komponenten. Ein neuer Quelltyp braucht eigene Konsistenz-, Metadaten-, Abbruch- und Restoretests. Ein neues Ziel braucht eigene Rechte-, Retention-, Schlüssel- und unabhängige Restoretests. Änderungen an Vertrauensgrenzen, Löschung, Format oder Schlüsselbesitz durchlaufen vor Implementierung die [Architekturentscheidung](../architecture/decision-template.md).

Ein Teilplan kann mehrere IDs nur teilweise abdecken. Der Abschluss benennt deshalb pro betroffenem Bereich, **welche Aussage** tatsächlich bewiesen ist. Die Kennzeichnung „umgesetzt“ allein ersetzt weder eine Sicherheitsbewertung noch eine Betriebsfreigabe.
