# Dauerhafte Metadatenaufträge für den Dateikatalog

2. November 2026, #17/#14/#19, REQ-RESTORE-001/002 und REQ-JOB-001. Implementierung des [Schema-13-Vertrags](../architecture/2026-11-02-catalog-intents.md); zweiter Schritt des [nativen Dateikatalogplans](../architecture/2026-11-02-native-catalog-browser.md).

## Verhalten

`CreateCatalogRequest` leitet aktuelle Rechte, erfolgreiche Pointreferenz und private opake Zielbindung am gemeinsamen Stateowner ab. Job, unveränderliche Absicht und gebundenes Audit werden zusammen gespeichert. Identische Retry-ID ist idempotent; veränderte Bindung, fremde Rolle/Scope, Widerruf, Recovery oder volle Auditablage verweigern die Anlage. Kein Catalogjob durch allgemeines Enqueue und keine Zielbox durch Katalogabsicht. Die private Intentstruktur mit Digests/Referenzen ist kein Netzwerkantwortformat.

Catalogfähigkeiten sind exakte Policy-/Ziel-ID-/Digesttupel mit vollständiger Policyabdeckung und defensiven Kopien im gemeinsamen Router. Fremde Bindungen bleiben ohne Versuch wartend. Ein geclaimter Catalogjob hält dieselben Quellen-/Repositorylocks wie Backup; Restore-Nichtstartbelege sind dafür ungültig. Ein syntaktisch gültiger Ergebnisdigest ist eine notwendige Stateprüfung, noch kein nativer Inhaltsbeleg. Bestehende native Adapter bieten weiterhin ausschließlich ihre bisherigen Arten an.

## Migration und Nachweise

Schema 13 ergänzt das feste Jobkind und die Katalogabsicht/-Auditaktion. `Open` verweigert alte Schemata. Explizite Migration aus 1–12 verifiziert zuerst die unabhängige Vorherkopie. Historische Recoveryarchive 4–12 bleiben isoliert und recovery_pending. Der feste Job-/Kindgraph wird mit aktiven Fremdschlüsseln in derselben Transaktion aufgebaut; begrenzte temporäre Kopien liegen ausschließlich im SQLite-Memorytempstore. Keine Abschaltung von FK, keine Bearbeitung von sqlite_schema/writable_schema.

Die Stateprobe enthält tatsächliche Restoreabsichten, einen dauerhaften Ablehnungsledger, eine aktive Ausführung mit drei Sperren und Admission sowie Poolzuordnungen. Zeilenhashes bleiben durch Migration und Vorherkopie gleich; anschließendes normales Öffnen fencet die vorherige Ausführung. Ein eigener Prozess wird nach Entfernung des Eltern-/Kindgraphs und erneut unmittelbar vor Commit beendet. In beiden Fällen bleibt die Originaldatenbank bytegleich, und die vollständige anschließende Migration besteht. Alte Leser verweigern Schema 13, temporäre Tabellen bleiben nicht zurück.

Go-Gesamttests und `go vet ./...` bestanden; Windows/amd64 und macOS/arm64 Cross-Builds bestanden. Raceprüfung: State 101,478 s, Jobs 13,568 s, Auditwire 1,009 s, bestanden. Diese Builds sind keine nativen Plattformabnahmen. Rechte-/Revocation-/Recovery-/Quota-/Retry-/Auditkollision-/Korruptions-/Scope-/Locktests und historische Migrations-/Recoverymatrix bestanden.

Tatsächliche Nativeprobe auf Rocky10, ausdrücklich opt-in mit gepinntem restic 0.19.1: Migration aus Schema 9 und 12, native Pointqualifikation und isolierter Restore mit Inhalts-/Metadatenvergleich bestanden, zusammen 17,122 s. Schema 9 behält die unbekannte historische Startfrist; Schema 12 behält ihre bekannte Bindung. Produktprüfungen wurden nicht für alte Testfixtures gelockert.

Zusätzlich tatsächlicher Server-/Runner-/Vault-/mTLS-/Literalrestore ohne Originalquelle nach Schema 13: API und Webformular einschließlich Retry, persistiertem Jobdetail, Neustart und unabhängigem 257-Einträge-Vergleich bestanden, 63,622 s. Dies ist ein nativer HTTP-/Webformularnachweis, kein neuer Chromium-/Dateibaumbrowsernachweis. Bereits qualifizierte Helperbinaries unverändert.

## Noch erforderlich

Nativer Catalog-Execute-/Inspect-/Ergebnis-/Recoveryowner, private begrenzte Ergebnisablage/Retention, erneute Berechtigungsprüfung beim Seitenlesen und die tatsächliche DE-/EN-Dateibaumoberfläche. Keine öffentliche Katalogaktivierung, keine Produktbereitschaft oder weitere Paketfreigabe. Labor-VM 192.168.1.173 weiterhin ohne aktuellen Testnachweis; Rocky10 192.168.1.119 bleibt getrennt. Keine Produktionsdaten, Cloudziele, Hostgeräte oder Poweraktionen.
