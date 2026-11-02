# Katalogaufträge und Verzeichnisnavigation über mTLS

2. November 2026, #17/#14/#19. Umsetzung des [Serververtrags](../architecture/2026-11-02-catalog-http-owner.md). Vorhandenen privaten Server-/State-/Vault-/Runnerowner erweitert, keine zweite Katalogengine oder Berechtigungsdomäne.

## Verhalten und Grenzen

Optionales catalogs unter LocalJobs.Restores referenziert ausschließlich bestehende private Registrybindings. Default aus; vollständige Policyabdeckung, SourceProcess und unveränderte Manifestgleichheit bleiben Pflicht. Der Schalter ist unabhängig von automatischen Restorejobs. Keine Provisionierung aus HTTP und keine stille Hochstufung alter Runtimes.

POST /api/v1/catalogs akzeptiert stabile ID, Pointjob-ID und opake Ziel-ID. Privates Binding wird aus tatsächlichem Statepoint und den Runtimebindings abgeleitet; der gemeinsame atomare CreateCatalogRequest prüft aktuellen Caller und legt Job/Intent/Audit an. 202 ist ausschließlich dauerhafte Absicht. Identische Retry-ID erzeugt keine zweite Ausführung, geänderte Auswahl wird verweigert.

POST /api/v1/catalogs/status akzeptiert ID; POST /api/v1/catalogs/directory zusätzlich relativen Pfad und expliziten nicht-null Offset. Gemeinsamer strenger Nichtbrowsertransport: POST, 32 KiB, application/json, keine Query-/Rawpath-/Origin-/Fetch-Ambiguitäten, keine unbekannten/doppelten Felder. Keine Verzeichnispfade in URLs. Antwort begrenzt auf eine 25er-Seite und höchstens 1 MiB plus 4 KiB Statusmetadaten.

Der gemeinsame native CatalogResult liefert öffentliche IDs, requested und bestätigte Point-/Abschluss-/Ablaufzeiten; Status queued/running/reconciling/failed/available/expired beziehungsweise unavailable bei zukünftiger Abschlusszeit. Verfügbare Daten optional als bereinigte Directoryseite. Status-only enthält keine Seite. Pending/Failed erzeugen keine native Datei-/Enginelektüre; nutzbare Ergebnisse verlangen endgültige passende State-Referenz sowie aktuelle Point-/Ziel-/Ergebnisbindung. Rechte vor/nach verwendbarer Ausgabe frisch am selben Storeowner prüfen. Dauerhafter Ablaufbeleg verhindert Datenrückgabe auch nach Zeitrücksprung. Beschädigter Beleg wird kein leerer Erfolg. Keine Root-/Snapshot-/Digest-/Secret-/Eigentümer-/Linkzielfelder.

Die bestehenden internen CatalogDirectory-Aufrufe delegieren an denselben Ergebnisowner; keine getrennte Vorschau-/HTTP-/Browserautorität. JSONrouten besitzen keinen Browserfallback. Die zukünftige Oberfläche muss über bestehenden Session-/CSRF-/Formowner arbeiten.

## Nachweise

Modell-/Transportproben: dauerhafte Anlage/Retry, pending Status/Directory ohne Mutation, unveränderte Jobanzahl, default/disabled/fehlender Leser, Methode/Query/Rawpath/Origin/Fetch/Content-Type/Größe/unknown/duplicate/ID/Ziel-/Scope-/Auditorgrenzen, fehlender/null Offset; private Konfiguration mit vollständiger Catalogpolicyabdeckung und atomarem Fehlschlag. Reine Modellprobe ist keine native Abnahme.

Tatsächliche Native-mTLS-Probe auf Rocky10, private synthetische Fixtures mit fixierten vorhandenen Engine-/Helperbinaries:

- Echter Backup-Point, danach Original am ursprünglichen Pfad nicht vorhanden. Neu provisioniertes CatalogJobs-Profil am tatsächlichen Server. Berechtigter registrierter BackupOperator legt per mTLS an und wiederholt dieselbe ID; nur ein Catalogjob/Versuch.
- Status queued/running/reconciling bis available, bestätigte Point-/Abschluss-/Ablaufzeit, status-only ohne Dateidaten. Alle 264 Einträge unabhängig vor Backup erfasst und vollständig über POST-Verzeichnisse/Seiten verglichen: Pfadmenge, Typen, Dateigrößen, Datei-mtime.
- Auditorzugriff und angemeldeter Operator mit fremdem Source-Scope verweigert. Nach tatsächlichem Widerruf wird der weitere Operatoraufruf als nicht authentifiziert abgewiesen, während Administratorzugriff bleibt. Traversal/negative Offsets abgewiesen; keine Uhrzeitautorität aus Netzwerkdaten.
- Kein Restoreziel, keine privaten Antwortfelder, no-store; geänderter Retry verweigert. Server-/Runner-/Store-Shutdown gejoint, State mit genau einem erfolgreichen Catalogversuch erneut geöffnet.
- Anschließende tatsächliche private Retention über internen Testclockparameter und erneuter Serverstart: HTTP liefert expired ohne Directorydaten, auch bei wieder früherer tatsächlicher Uhrzeit. Widerruf bleibt wirksam. Kein Hostzeitwechsel oder realer 24-h-Dauerlauf behauptet.

Kombinierte echte Native-Race-Matrix einschließlich aller bisherigen Katalog-/Retention-/Provenienz-/Claimverlustfälle, neuem Catalog-mTLS-Pfad und unverändertem tatsächlichem API-/Webformular-Literalrestore: PASS **277,064 s**. Der bestehende Restorevergleich umfasst weiterhin unabhängig 257 Inhalte/Metadaten. Ergänzter angemeldeter fremder Source-Scope sowie tatsächliche Retention/expired nach Serverneustart separat unter Race gegen denselben Native-mTLS-Owner bestanden: **17,250 s**. Go-Gesamttests und Vet bestanden; Server-Race **14,188 s**, restic-Race **16,419 s**, Windows/amd64- und macOS/arm64-Builds bestanden. Cross-Builds sind keine nativen Plattformabnahmen.

## Noch erforderlich

Gemeinsame DE-/EN-Dateibaumoberfläche mit bestehenden Formularen, Session/CSRF, Dark/Light/System, Pfadnavigation ohne URLs/Storage, Auswahl/Vorschau/stabiler Retry-ID, pending/expired/error/retry sowie echten Browser-/Accessibility-/Fehlerproben. Öffentlicher Anschluss ist kein abgeschlossener UI-/Plattform-/Scale-/Betriebs-/Labor-VM-Nachweis. Kein weiteres Arbeitspaket oder v1 freigegeben. Keine Produktionsdaten, Hostgeräte, Cloud- oder Poweraktion.
