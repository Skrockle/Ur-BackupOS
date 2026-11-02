# Gesicherte Dateien im Browser auswählen — #17/#19

2. November 2026. REQ-RESTORE-001/002, REQ-UI-001–005; SEC-004/005/011/016/020. [Entscheidung und Sicherheitsprüfung](../architecture/2026-11-02-browser-catalog-flow.md).

## Bedienung

Aufträge → Wiederherstellung vorbereiten → Sicherungspunkt und Restoreziel wählen → **Dateikatalog laden**. Die Aktion erstellt einen eigenen begrenzten Metadatenauftrag. Er benutzt denselben Runner, Vault und Quellen-/Repositorylocks wie die vorhandene native Katalogbeschaffung. Die zufällige Restoreentwurfskennung bestimmt die stabile Katalogkennung; identische Wiederholung legt keinen zweiten Auftrag an. Nach Änderung von Punkt/Ziel einen neuen Entwurf öffnen; widersprüchliche Wiederholung derselben Kennung wird nicht umgedeutet.

Der Katalog zeigt je Seite bis zu 25 direkte Kinder mit Literalname, Typ, Größe und Änderungszeit/UTC. Verzeichnis öffnen, Parent und vorige/nächste Seite verwenden geschützte POSTs. **Hinzufügen** erweitert die minimale Auswahl, **Entfernen** entfernt einen Entwurfspfad. Verzeichnisse schließen Nachkommen ein; ausgewählte Vorfahren ersetzen einzelne Nachkommen in der kanonischen Menge. Symlinks bleiben Blätter. Nicht unterstützte Literalnamen sind sichtbar, ohne Hinzufügen. Ganze Quelle ausschließlich ausdrücklich über **Ganze Quelle auswählen**. Maximal 32 Pfade/16 KiB nach dem vorhandenen gemeinsamen Auswahlvertrag.

**Auswahl übernehmen** führt mit derselben Restorekennung und den ausgewählten Pfaden in die bestehende Vorbereitung zurück. Danach Vorschau prüfen → Auftrag anlegen → tatsächlich gespeichertes Detail. Der Dateikatalog und seine Pointzeit sind Beobachtungen, keine Secret-/Start-/Restoreabschlussautorität. Auch nach sichtbarer Auswahl prüfen die vorhandenen Owner Rechte, Point und Auswahl vor der tatsächlichen Ausführung neu.

Queued/running/reconciling zeigen Zustand und manuelles Aktualisieren. Leere Verzeichnisse haben eigenen Text und Parentnavigation. Abgelaufen/failed/unavailable geben keine Auswahl frei und erläutern die Wiederaufnahme. Keine automatische Wiederholung mit neuer Kennung. Eingabefehler aus der bisherigen manuellen Auswahl werden vor Kataloganlage im vorhandenen Formular mit erhaltener ID/Eingabe gezeigt. Die geschlossene native Disclosure hält Punkt-/Ziel-/Katalogkennungen, tatsächlichen Quellzeitpunkt und Ablaufzeit abrufbar, während die Dateiliste zuerst erscheint.

Nur ein ausdrücklich provisioniertes privates automatisches Restoreprofil mit Catalogs-Fähigkeit erhält den Einstieg. Bestehende Profile werden nicht still aufgewertet. Die manuelle Auswahl bleibt ohne Catalogs verfügbar. Keine zusätzliche UI-Laufzeit, kein Enginezugriff aus dem Browser, keine privaten Roots/Snapshotreferenzen/Digests/Linkziele/Eigentümerattribute. Keine Pfade in URLs oder Browserstorage.

## Gemeinsame Owner und Sicherheitsgrenzen

Browser-Session/Origin/CSRF, strenger skalarer Formparser und 64-KiB-Restorelimit bleiben gemeinsam. Kataloganlage delegiert an CreateCatalogRequest; jede Ansicht bindet die aktuelle Absicht an Punkt/Ziel und verwendet CatalogResult mit frischen Rechten und nativem Ergebnis-/State-/Bindingcheck. Navigationsziele müssen zur frisch gelesenen Seite/Parent passen; Seitenwechsel nur auf tatsächlich vorherige/nächste Offsets. Mehrere Aktionen, doppelte Felder, fremde IDs und falscher CSRF werden verweigert. Hiddenwerte sind keine Autorität.

browserConfigurationForm erhält die eingebettete Catalogvariante und optionale FactsLabel-Disclosure. Dieselben Templates, Fakten, Farben, Zahlen-/Zeit-/Textkataloge und der Unsaved-Dialog werden verwendet. Benannte Submitbuttons brauchen ihren ausgewählten Namen/Wert trotz Busy-Disable: der gemeinsame Pendingowner trägt genau den gewählten Button als Hiddenfeld ein, bevor er den Button deaktiviert. Die tatsächliche Chromiumübertragung ist für add/open/page/remove/use geprüft. Keine Inlinehandler oder Abschwächung der CSP.

## Tatsächliche Prüfungen

- Neuer TLS-/Sessiontest zuerst rot: Dateikatalogeinstieg fehlt (200 ohne Aktion). Nach Anschluss grün. TestBrowserCatalogScopedSelectionAndRetry prüft aktuelle Rechte, Auditor-/fremde Point-/Zielverweigerung, ungültige manuelle Auswahl mit Werterhalt, Anlage/Retry genau ein zusätzlicher Metadatenjob, Auswahl/Verzeichnis-/Seitennavigation, minimale Vorfahrenselektion, Entfernen/Übernehmen, escaped Unicode-/HTMLähnliche Namen, leeres Verzeichnis, negative/fremde/mehrdeutige Aktionen und Offsets, doppelte Felder, falschen CSRF, pending/expired/failed ohne Auswahlfreigabe und echten Identitätswiderruf. Kein Restorejob oder Ziel aus diesen Aktionen.
- **Chromium 151.0.7922.34 / axe 4.10.3:** drei getrennte private Zustandsfixtures available/queued/expired, jede DE/EN und Dark/Light/System. Tatsächlicher Tastaturablauf einschließlich native Selectpopup und Factsdisclosure, named-button-POSTwerte, 25er-Pagination, Hinzufügen/Entfernen, Parent, leerer Knoten, konservative Literal-Auswahl, Unsaved/Escape, 390px mit tabelleneigenem Scrollbereich und ohne Seitenoverflow. Auswahl → Vorbereitung → Vorschau → gespeichertes Detail, stabile ID, kein Pathstorage/keine externen Requests. **28 Katalog-axe-Ansichten ohne gefundene A/AA-Verstöße**. Das sind synthetische UI-/Stateprojektionen, keine native Backupqualifikation. Synthetische TLS-CA ausdrücklich vertraut; TLS-Prüfung aktiv.
- Bisherige Browser-/Accessibilitymatrix **39 Prüfgruppen** sowie bestehende DE/EN-Restorebrowserprobe erneut bestanden. Linux-CI führt jetzt zusätzlich dieselbe Katalogmatrix aus; actionlint **1.7.12** bestanden.
- **Echte native Raceprobe auf Rocky10:** zusätzlicher browser-catalog-Modus von TestNativeServerOwnsPinnedLiteralRestoreWithoutSource. Tatsächlicher Backupabschluss, Originalquelle am bisherigen Pfad entfernt, neu geöffneter Server mit ausdrücklich gepinntem Catalogs-/Restoreprofil, Anmeldung/CSRF/Origin, dauerhafte Kataloganlage, tatsächliche Verzeichnis-/25er-Seitennavigation, Auswahl des gesicherten small-Verzeichnisses, Übernehmen in die bestehende Vorbereitung und Vorschau ohne Ziel. Danach echter gemeinsamer Runner/Vault/Helperrestore, unabhängiger Vergleich von **257 Inhalts-/Metadateneinträgen**, genau ein Catalogversuch und ein Restoreversuch, sauberer Storejoin und historisches Wiederöffnen. Erstlauf **39,008 s** bestanden; abschließende kombinierte Matrix API/browser-form/browser-catalog **106,443 s** bestanden (33,59 / 33,94 / 37,88 s), jeweils 257 Einträge unabhängig verglichen; keine Chromiumbehauptung aus diesem separaten nativen HTML-Formtest. /readyz bleibt 503.
- Vollständige Go-Tests und Vet bestanden, finaler Server-Race **14,807 s**, Windows/amd64- und Darwin/arm64-Crossbuilds, gofmt und Diffprüfung bestanden. Native Opt-in-Prüfung bleibt getrennt von übersprungenen Standard-Nativelabtests; Crossbuilds bestätigen keine Plattformrestores.
- DESIGN.md-Lint: keine Fehler/Warnungen. Strikter Premiumaudit ausgeführt, weiterhin **nicht grün**: exakt dieselben acht actionless-button-Befunde wie im vorhandenen eingecheckten Bericht (Datei/Zeile/Regel/Schwere verglichen). Der statische Detektor erkennt die vorhandenen externen JS-Listener nicht; echte Theme-/Sprach-/Unsaved-/Suchaktionen sind in der Browserprobe geprüft. Keine neuen Befunde, Dummyhandler oder Auditor-/CSP-Abschwächung. [Aktueller statischer Beleg](evidence/2026-11-02-catalog-premium-audit.json).

## Reconcile drift

| Vertrag | Beleg | Ergebnis |
| --- | --- | --- |
| Gemeinsame Tokens, Go-SSR, Form-/Session-/CSRFowner | vorhandene Form mit Catalog-/FactsLabelvariante, keine neuen Farben/Fonts | MATCH, dokumentierte Variante |
| Natürlicher Formularfluss, getrennte Tabellen-Scrollverantwortung | breite Katalogform, ausschließlich Tabelle mit 44rem Mindestbreite und horizontalem Scrollen | MATCH, Browser 390px |
| Native Steuerung, pessimistische Writes, DE/EN | gemeinsame Buttons/Selects/Disclosure und frische Store-/Catalogchecks | MATCH, echte Browser-/TLSprobe |
| Statischer Auditor und strikte CSP | acht identische alte Befunde, reale externe Listener | bekannte Toolgrenze bleibt sichtbar |

## Grenzen und nächster Releaseumfang

Alle tatsächlichen nativen Läufe hier sind **Rocky10/192.168.1.119**, nicht die weiterhin unqualifizierte Labor-VM **192.168.1.173**. Nur synthetische private lokale Linux/amd64-Fixtures; keine Produktdaten, Hostgeräte, Cloudziele, Sleep-/Poweroffaktionen oder echten 24-h-Wartezeiten. Statusprojektionen queued/expired in der UI sind synthetisch; die separate native HTTPprobe qualifiziert tatsächlichen Ablaufbeleg/Retention/Neustart.

Sichtbare weitergehende Restorezeit-/RPO-/Prüfalterinformationen, vollständige Eigentümer-/ACL-/Volume-/Plattform-/Anwendungs-/Archivmatrix, volle Medien und physische Ausfälle sowie unabhängige Sicherheits-/Betriebs-/Accessibilityabnahme bleiben v1-Gates. Dieser Dateikatalog schließt weder AP08/AP09 noch v1.

## English

Jobs → Prepare restore → choose backup point/destination → Load file catalog. This submits a separate metadata job. Refresh pending views explicitly. Browse directories/pages and add/remove literal paths; directories include descendants. Use selection returns to the existing preparation with the same restore ID, then review the preview and create the job. Expired/failed catalogs allow no new selection; open a new preparation for a new request. No paths in URLs/storage and no private roots, snapshot IDs, digests or secrets. Native and synthetic UI qualification are separate; this is not a product release.

## Bereinigte Belege

[Native Race-Matrix](evidence/2026-11-02-browser-catalog-native-race.txt), [Available DE/EN](evidence/2026-11-02-catalog-available-browser-result.json), [Queued DE/EN](evidence/2026-11-02-catalog-queued-browser-result.json), [Expired DE/EN](evidence/2026-11-02-catalog-expired-browser-result.json).

![Deutscher Katalog, Dark](evidence/2026-11-02-catalog-available-de-dark.png)

![English catalog, Light](evidence/2026-11-02-catalog-available-en-light.png)

![English selection, 390px](evidence/2026-11-02-catalog-selected-en-narrow.png)


## CI-Abschluss und explizite Linkregression

Der vollständige UIstand [07ffea8a](https://github.com/Skrockle/Ur-BackupOS/commit/07ffea8af9f7a22658d5a32038c31c23adfa5c35) hat [CI 41436402532](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41436402532) mit allen acht Jobs terminal erfolgreich durchlaufen, einschließlich tatsächlicher neuer Linux-Katalogbrowsermatrix und Linux-/macOS-Race. Kein Produktrelease daraus.

Abschlussreview ergänzt zwei explizite Assertions: Symlink in der tatsächlich geöffneten Rootseite verweigert den Öffnen-POST (nicht nur einen fremden Namen auf anderer Seite), und Chromium prüft die wirklichen Buttonwerte auf fehlenden Öffnen-Befehl für den Link sowie fehlenden Hinzufügen-Befehl für den Backslashnamen. Gezielter TLS-Test und erneute vollständige available-DE/EN-/Theme-/390px-/Axe-Browserprobe bestanden. Reine Nachweisverstärkung, keine Laufzeit-/CSP-/Rechteänderung.
