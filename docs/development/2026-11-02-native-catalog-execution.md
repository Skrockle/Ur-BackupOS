# Nativer Katalogauftrag mit dauerhaften Ergebnissen und Reconciliation

2. November 2026, #17/#14/#19. Umsetzung des [nativen Katalogvertrags](../architecture/2026-11-02-native-catalog-execution.md) am gemeinsamen Store/Vault/Runner. Kein eigenständiger Laborcontroller und kein öffentlicher Dateibaumbrowser.

## Implementiertes Verhalten

`restic.Config.CatalogJobs` ist ein privates manifestgebundenes opt-in. Es setzt vorhandene private Restorezielpins und das qualifizierte SourceProcess-Profil voraus; automatische Restorejobs sind dafür nicht erforderlich. Vollständige Policyabdeckung und exakte Catalogfähigkeiten. Bestehende Profile bleiben standardmäßig ohne Catalogart; keine automatische Hochstufung. Ein geändertes Flag verlangt eine ausdrücklich neu provisionierte Runtime. Noch kein Catalogschalter im öffentlichen Server-/HTTP-/Browserprofil.

Der Auftrag verwendet gemeinsame Quellen-/Repositorylocks, aktuelle Claims, den bestehenden Vault und Claimbeobachter. Eigene Metadatenabsicht statt fingierter RestoreRequest. Vor nativen Aufrufen geschütztes Requestjournal: Instance/Job/Policy/Execution/Attempt, Intent-/Bindingdigest sowie Digest des vollständigen manifestierten Runtime-/Verzeichnistupels. Der erste native Aufruf beachtet das Startfenster; belegtes Nichtstarten kann ohne Versuchverbrauch deferieren. Observer erneuert keine Lease; gemeinsamer Runner bleibt Owner.

Vollständige native Pointqualifikation und authentifizierter Katalogleser werden mit Restore geteilt. Keine Originaldateisystemlektüre für den Katalog. Nur das [bereinigte kanonische Anzeigeformat](../architecture/2026-11-02-catalog-display-payload.md) wird abgelegt. Unveränderliches Result bindet Request, wirklichen Snapshot/Metadatendigest und Pointzeit, Payloaddigest/-länge, Erstellzeit und explizite Ruhe. Native Prozesse müssen beendet/eingesammelt und tatsächliche native Locks abwesend sein. Ausschließlich `Store.Resolve` bestätigt den Resultdigest als Metadatenerfolg und gibt Ressourcen frei.

Ein Result-/Payloadpaar authentifiziert sich nicht durch passende selbst gespeicherte Digests. Vor dem ersten Storecommit verlangt Inspect die unveränderte authentifizierte Publikation im aktuellen Owner. Nach Neustart ohne bestätigte State-Referenz wird unter dem frischen Reconciliationclaim der gesamte native Katalog erneut gelesen und mit exaktem Fingerprint/Länge und Pointzeit verglichen. Bekannte Publikation darf nicht als Abwesenheit umgedeutet werden. Bestätigte State-Referenz muss weiterhin zum unveränderten Result passen.

Recovery prüft jeden Katalogprefix bidirektional gegen State, Intent, Runtime und tatsächlichen Pointbestand. Verwaiste/widersprüchliche Daten sperren den Adapter. Unvollständiger Request oder vollständig lesbares Teilpayload sind kein Erfolg; erst frische Inspektion unter gehaltenem Prozessguard und tatsächlicher Ruhe kann Abwesenheit bestätigen. Teilbundles ohne verifizierte Grenze bleiben unbekannt. Keine Entfernung nativer Locks oder Wiederholung einer unbekannten Ausführung.

`CatalogDirectory` ist ausschließlich ein interner Leser: aktuelle RestoreNew-Rechte vor und nach der Lektüre, erfolgreicher Statejob, exakter Resultdigest, aktueller Point und private Zielbindung. Keine Engine oder Secretfreigabe pro Seite, keine Zielbox, keine Root-/Snapshot-/Digestausgabe. 25er-Seiten, bereinigte Typen/Größen/UTC-mtime, Symlinks als Blätter. Leser verweigert Ergebnisse ab 24 Stunden sowie zukünftige Erstellzeit.

## Nachweise auf Rocky10

Nur synthetische private opt-in Fixtures, unveränderte fixierte Engine-/Helperbinaries. Native Linux/amd64-Backendprobe; kein Nachweis für 192.168.1.173, andere Plattformen oder Produktbereitschaft.

- Gemeinsamer Runner erzeugt tatsächliches Backup, danach Originalwurzel am ursprünglichen Pfad nicht vorhanden. Catalogjob über echte Vault-/Enginekette erfolgreich im ersten Versuch; Restore-Elternroot bleibt leer.
- Alle **264 Einträge** aus unabhängigem vor dem Backup erfasstem Quellmanifest mit paginiertem Katalog verglichen: vollständige Pfadmenge, Typen, Dateigrößen und Datei-mtime. Nach erneutem Adapteröffnen/Recovery gleicher vollständiger Baum, nicht lediglich gleiche erste Seite. Inhalte/ACLs werden durch die Anzeige nicht als wiederhergestellt behauptet.
- Fehlendes Ergebnis, manipuliertes Payload/Result, verwaister Prefix und fehlender tatsächlicher nativer Point sperren Recovery; Wiederherstellung ausschließlich der Testfixtures macht Recovery wieder gültig. Unauthentifizierter angeblicher Administrator erhält keine Seite.
- Controllerverlust vor Storeabschluss: vollständiger Resultbeleg, Request allein und Payload ohne Result. Quellen-/Repositorylocks über State-Neuöffnung erhalten. Erst frischer Reconcilingclaim/Inspect/Resolve bestätigt Erfolg oder echte Abwesenheit; vorheriger Backupclaim bleibt ohne Versuch. Danach Backupclaim möglich; Catalog bleibt bei Versuch 1. Teilpayload wird nicht zu Erfolg rekonstruiert.
- Zusammenpassendes gefälschtes Payload-/Resultdigestpaar ohne bestätigte State-Referenz sowie gefälschte Pointzeit werden nach Neustart durch tatsächliche native Neuauthentifizierung abgewiesen. Negative Beobachtung im gleichen Owner darf die bekannte authentifizierte Publikation nicht vergessen. Kein Unlock oder Seitenzugriff aus diesen Fälschungen.
- Tatsächlichen gepinnten eigenen cat-Prozess anhand Binary/Repository und pidfd identifiziert/gestoppt; dauerhaften Claim auf Unknown gesetzt. Observer beendet und joint die Prozessgruppe, Pointdatei unverändert, keine Resultpublikation und keine Freigabe der Storesperren. Geschlossener Owner meldet Ungewissheit, alle Callbacks sind gejoint.

Finale vollständige Native-Katalogmatrix unter Race: **PASS 134,055 s**, inklusive sechs Reconciliation-/Manipulationsvarianten und Claimverlust. `restic`-Paket-Race **12,481 s** bestanden. Go-Gesamttests, Vet, Windows/amd64- und macOS/arm64-Builds bestanden; Cross-Build ist keine native Plattformabnahme. Neuer gemeinsamer CI-Fuzztarget `FuzzCatalogJournalRecords`, zwei Worker/zehn Sekunden: **53.676 Ausführungen**, PASS **11,017 s**. Eintrags-/Bytequota zählt auch unbestätigte Daten, inklusive tatsächlich angelegter synthetischer Sparse-Dateien am 256-MiB-Limit.

Unveränderter vorhandener nativer Serverrestore zusätzlich erneut geprüft: tatsächlicher API-/Webformularablauf mit mTLS, Retry, Runner/Vault/Launcher, fehlender Originalquelle und unabhängigem 257-Einträge-Inhalts-/Metadatenvergleich, PASS **60,249 s**. Dies ist ein bestehender Restore-Regressionstest, kein Catalog-HTTP-/Chromiumnachweis.

## Noch offen

Pro Payload maximal 64 MiB; maximal 32 Payloads/256 MiB je Runtime, auch für unvollständige Daten. Erschöpfung verweigert weitere Ablage. Physische automatische Retention ist ausdrücklich noch nicht implementiert: abgelaufene Daten bleiben im privaten Runtimeverzeichnis und zählen weiter. Erst qualifizierte dauerhafte Ablauf-/Tombstonebehandlung vor Dateientfernung darf sie freigeben; kein Löschen aktiver/unbekannter Vorgänge. Ein aktueller Uhrzeitvergleich ersetzt keinen dauerhaften Schutz vor Wiederbelebung nach Zeitrücksprung.

Danach aktuelles Serverprofil/Transport, berechtigtes öffentliches Seitenlesen und echte gemeinsame DE-/EN-Dateibaumoberfläche einschließlich Browser-/Accessibility-/Faulttests. Native Scale-/ACL-/Volume-/Betriebs-/weitere Plattform-/unabhängige Abnahmen bleiben erforderlich. Keine zusätzliche Paket-/v1-Freigabe, keine Änderung an Produktionsdaten, Hostgeräten, Cloudzielen oder Powerzustand.


## CI-Plattformgrenze nach dem ersten Push

CI 41421579338 für 0a24744 bestand Linux/macOS, Fuzz/Vet/Schwachstellenscan und Cross-Builds; der Windows-Unitjob scheiterte an den neuen privaten Journal-/Quota-FS-Fixtures. Diese verwendeten die absichtlich auf Windows verweigerte private Runtime-Dateisystemschicht ohne ihren bestehenden Plattformguard. Korrektur: dieselbe Supported-Grenze wie bei den vorhandenen privaten FS-Fixtures vor jeder Anlage prüfen; zusätzlich auf nicht unterstützten Systemen explizit Initialisierung mit CatalogJobs und jede Zielanlage verweigert nachweisen. Reine Codec-/Scope-/Zeitprüfungen bleiben plattformübergreifend aktiv. Keine Abschwächung des Produktcodes und keine Behauptung nativer Windows-Backendqualifikation. Die Folge-CI ist separat zu prüfen.
