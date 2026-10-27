# AP03 / #13: Identitäts- und Berechtigungsarbeit

[Sicherheitsentscheidung](../../architecture/2026-10-27-access-control.md), [Issue #13](https://github.com/Skrockle/Ur-BackupOS/issues/13). Gemeinsame Go-Codebasis, vorhandene mTLS-Serverbasis und SQLite/Jobsteuerung. Keine realen Nutzdaten, Schlüssel oder Geräte für Tests. SEC-004–008/019/022; REQ-CLIENT-001, REQ-UI-002, REQ-OPS-003.

- [x] Gemeinsame Rollen-/Objektentscheidung und begrenzte private Bindungen implementieren; alle Ressourcen eines Archivjobs prüfen. Lesenden Jobstatus an echte mTLS-/SQLite-API anbinden. Bestehende Status-/Scrapergrenzen erhalten.
- [x] Internen Browser-Sitzungs-/CSRF-Vertrag mit direkter Request-Negativmatrix und begrenzten Ressourcen implementieren; bis zum Audit-/Lifecycleanschluss keine Schreibendpunkte freigeben. Noch kein öffentlicher Login-/Logoutendpunkt.
- [ ] Persistente Enrollment-/Identitäts-/Rotation-/Entzugsverwaltung mit ausdrücklicher geprüfter Migration konkretisieren und implementieren. Abbruch und bestehende TLS-Verbindungen prüfen.
- [ ] Geschützte Secretübergabe und bereinigtes geschütztes Audit inklusive Marker-/Export-/Recoverytests umsetzen; Verschlüsselungsfreigabe an tatsächlich qualifizierten Dienstebereich binden.
- [ ] Gesamttests, Vet, Race/CI, Dokumentation und Issueabnahme. #13 bleibt bis zum vollständigen Nachweis offen.

Stufe 1 hat keine neue Datenbankversion und führt keine Backendoperation aus. Statische Fingerprintkonfiguration ist kein dynamischer Identitätsdienst. Rückfall lehnt neue Konfigurationsfelder/Rollen ab, statt sie auf unsichere Vorgaben umzudeuten. Tests müssen echte vorhandene Policys auflösen, anstatt die behaupteten Ressourcen des Aufrufers zu prüfen.

Begonnen nach Abnahme AP02: Commit `fae85af`, CI 40474422393 vollständig erfolgreich. Weitere Ausführungsnachweise werden hier ergänzt.

27. Oktober 2026: `internal/access` und gemeinsame ID-Validierung implementiert. Rollenmatrix zuerst RED → GREEN, echte mTLS-Anfragen an vorhandene temporäre SQLite-Jobs geprüft. Fremde Quellen/Repositories und nur teilweise erlaubte Archivziele werden 404, Scraper bleiben 403 außerhalb von Metriken. Private Bindungen werden kopiert; doppelte Identitäts-IDs führen zum Startfehler (funktionaler Regressionstest RED → GREEN).

Interner Sitzungsvertrag: 128 aktive Sitzungen, höchstens vier pro Zertifikat, 30 Minuten absolute und fünf Minuten Idlefrist, Bindung an erneut geprüfte Zertifikatskennung, sichere Hostcookies, exakter Origin und Go-CrossOriginProtection plus eigener sitzungsgebundener CSRF-Token. Beide Tokens liegen in der Sitzungstabelle ausschließlich als SHA-256-Hash. Negativtests verwenden synthetischen verifizierten TLS-Zustand in HTTP-Requests; das ersetzt noch keinen aktivierten Browserendpunkt oder echten Widerruf. Nebenläufige Sessionerzeugung hält die Quote ein. Cookie-/CSRF-/Login- und Quoten-APIs zunächst RED → GREEN.

Lokal Go 1.27.3/Linux amd64: `gofmt`, vollständige Tests und `go vet ./...` bestanden. [Bedienung und offene Grenzen](../../development/2026-10-27-access-control.md). CI/Race für diesen Teilstand folgen nach Veröffentlichung; AP03 insgesamt bleibt offen.

[Erster Code ef82e95](https://github.com/Skrockle/Ur-BackupOS/commit/ef82e959163ac0b86b1561bbd278cd0a004dd928), [CI 40488389780](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40488389780): alle acht Jobs erfolgreich einschließlich Linux-/macOS-Race. Anschließend Sitzungsfristen zusätzlich an verstrichene Laufzeit und Uhrzeit gebunden; Zertifikatsfrist bewahrt den monotonen Prozessbezug. Eigenständiger absoluter Fristtest funktional RED → GREEN. Keine Hostuhr verändert und kein echter Standby-/Resume-Nachweis behauptet. CI für diese Nachhärtung folgt separat.

Fristnachhärtung [5d60c98](https://github.com/Skrockle/Ur-BackupOS/commit/5d60c98cac818a21b0a9437ef327b395978989ce): [CI 40489465472](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40489465472), alle acht Jobs erfolgreich. Danach parallele Sitzungsanfragen gehärtet: die öffentliche Schnittstelle verwendet selbst `time.Now`, und anders herum abgearbeitete Requests dürfen weder die letzte Aktivität zurücksetzen noch eine gültige Sitzung verwerfen. Reproduzierbarer Reihenfolgetest RED → GREEN; zusätzlich öffentliche Schnittstelle mit 32 parallelen Requests geprüft. Ganze lokale Suite/Vet bestanden; nativer CI-Beleg für diesen letzten Code folgt separat.

Die öffentliche Uhrzeitaufnahme erfolgt zusätzlich innerhalb derselben Sitzungssperre wie Prüfung/Erzeugung/Logout. Dadurch können gleichzeitig begonnene Logins keine neueren Sessions als scheinbar aus der Zukunft stammend entfernen. Blockierter Login als funktionaler Regressionstest RED → GREEN; Sitzungs-/Serverpakete und Vet erneut bestanden. Alle Zeitwert-Testhilfen bleiben paketprivat, nicht Teil einer vom Serveraufrufer lieferbaren Zeitquelle.
