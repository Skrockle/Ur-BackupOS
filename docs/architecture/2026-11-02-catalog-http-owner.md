# Katalogaufträge und begrenzte Seiten am vorhandenen Serverowner

2. November 2026, #17/#14/#19. Entwicklungsentscheidung vor Umsetzung; erweitert [native Katalogausführung](2026-11-02-native-catalog-execution.md) und [Retention](2026-11-02-catalog-retention.md). REQ-ARCH-002, REQ-RESTORE-001/002, REQ-UI-001–003; SEC-006/008/011/016/019/020/021.

## Autorität und Datenfluss

Optionales catalogs-Flag unter dem vorhandenen privaten LocalRestores-Profil. Es referenziert dieselben existierenden privaten Registrybindings; keine Provisionierung oder stillschweigende Änderung einer bestehenden Runtime. Native Manifestgleichheit, vollständige Policyabdeckung und SourceProcess-Profil bleiben Pflicht. Default aus; Catalogfähigkeit ist unabhängig von automatischen Restorejobs, kein Restoregrant durch den Browser.

POST /api/v1/catalogs nimmt ausschließlich stabile Job-ID, Pointjob-ID und opake Ziel-ID entgegen. Privates Binding anhand des tatsächlichen Statepoints und der unveränderlichen Runtimebindings auswählen, dann gemeinsamen CreateCatalogRequest-Owner mit aktuellem Caller aufrufen. Keine Snapshot-/Policy-/Root-/Digest-/Secretautorität aus Netzwerkdaten. 202 bestätigt ausschließlich dauerhafte Absicht; identische Retry-ID bleibt identisch, geänderter Inhalt wird verweigert.

POST /api/v1/catalogs/status nimmt nur ID entgegen, POST /api/v1/catalogs/directory zusätzlich relativen Verzeichnispfad und Offset im Body. Keine Namen/Pfade in URLs oder Browserstorage. Gemeinsamer strenger mTLS-Nichtbrowser-JSONtransport mit 32-KiB-Grenze, exakten Feldern, Methode/Content-Type/Query-/Origin-/Fetch-Grenzen. Browser später ausschließlich über bestehenden Session-/CSRF-/Formowner; kein CORS-/Formfallback auf diesen JSONrouten.

Gemeinsamer nativer Katalogleser liefert bereinigten Status: queued/running/reconciling/failed/available/expired/unavailable, angefragter Point/Ziel, Anforderungszeit und bei gültigem Abschluss Point-/Abschluss-/Ablaufzeit sowie optionale begrenzte Directoryseite. Aktuelle RestoreNew-Rechte und Root-/Point-/Ergebnisbindung vor und nach nutzbarer Ausgabe prüfen. Nur tatsächlich endgültiger passender Statebelegdigest macht ein Ergebnis available; dauerhaftes retired oder erreichte Altersgrenze macht es expired. Pending/Failed haben keine Datei-/Enginelektüre oder Seite. Beschädigter/unsicherer nativer Beleg bleibt Fehler, niemals leerer Erfolg oder neuer Grant.

## Schutzprüfung und Nachweise

Schutzgüter: Kopien, Schlüssel, Dateimetadaten, Quellen-/Zielgrenzen und Schedulerzustand. Untrusted: IDs, Pfade/Offsets, JSON/Formwerte und native Datei-/Journalbytes. Bestehenden State/Vault/Runner/HTTPowner erweitern; keine zweite Katalogdatenbank, Enginepipeline, Sitzung oder Berechtigungslogik. Fertige Seiten starten keine Engine. Keine Secret-/Root-/Snapshot-/Digestfelder in Antworten. Status-/Seitenlesen erzeugt keine Jobs, Ziele oder Hostaktion. Bekannte Nichtverfügbarkeit ist vom Status eines wartenden Auftrags unterscheidbar; keine automatische neue ID bei Antwortverlust.

Pflicht: Profil-/Default-/Mutation-/Rootwechseltests, tatsächliche mTLS-Anlage/Retry/Status/Seiten gegen native Runner mit fehlendem Original, Scoped-/Revocation-/Recovery-/Transport-/Pfad-/Offset-/Retired-/Manipulationsfälle, Größen-/Antwortgrenzen und Regression bestehender Restorepfade. Öffentliche DE-/EN-Dateibaumoberfläche und Browser-/Accessibilityqualifikation separat; keine v1-/Plattform-/Labor-VM-Abnahme allein aus API-/Nativeproben. Keine Produktionsdaten, Hostgeräte, Cloud-/Poweraktionen.
