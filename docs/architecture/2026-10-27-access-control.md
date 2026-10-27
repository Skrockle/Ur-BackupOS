# AP03: Identitäten, Rollen, Sitzungen und Secretgrenzen

Stand: 27. Oktober 2026. Status: vorläufige Entwicklungsentscheidung; Produktfreigabe bleibt bis zur vollständigen Identitäts-/Secret-/Auditabnahme gesperrt. Verantwortlich: Projektentwicklung, unabhängiger Sicherheitsreview als Folgegate. [Issue #13](https://github.com/Skrockle/Ur-BackupOS/issues/13). Anforderungen REQ-CLIENT-001, REQ-UI-002, REQ-OPS-003; SEC-001–008/011/019/020/022.

Fortschreibung: [persistente Zertifikatsbindungen und native Aufnahme-/Rotations-/Widerrufswege](2026-10-27-persistent-identities.md) ergänzen die hier dokumentierte erste Stufe. Browser-Schreibpfade, eigene CA-Ausstellung und Secret-Vault bleiben gesperrt.

## Entscheidung und Stufen

Ein gemeinsames Go-Paket `internal/access` entscheidet anhand serverseitig gebundener Identität, Rolle und vollständigem Quellen-/Repositoryumfang. Keine Rolle oder Objektzuordnung aus Agenten-/Browserberichten übernehmen. Administratoren dürfen administrieren; Backupoperatoren dürfen zugewiesene Objekte lesen/sichern/kopieren und in neue Ziele restaurieren. Prüfer lesen zugewiesene Objekte. Überschreiben, Identitäts-/Speicheränderung und Bereinigung bleiben administrativ. Scraper haben ausschließlich Metrikrechte; der vorhandene Entwicklungsstatuszugang bleibt auf den bisherigen aggregierten Status beschränkt. Unbekannte Rollen, Aktionen, leere/ungültige Bereiche und unvollständige Objektzuordnungen werden verweigert.

Die erste Stufe verwendet ausdrücklich konfigurierte mTLS-Fingerprints als bestehende Vertrauensgrenze. Neue menschliche Rollen erhalten in der privaten Serverkonfiguration eine ID und explizite Quellen-/Repositorylisten. Jede Anfrage wird weiterhin auf CA, Ablauf und Fingerprint geprüft. Der erste reale Produktanschluss ist das lesende Abrufen eines vorhandenen Jobs: seine Policy bestimmt die tatsächlich benötigte Quelle und beide Archivziele. Der Anfragende kann diese Zuordnung nicht selbst behaupten. Globale Statussummen enthalten weiterhin keine Kennungen.

Diese Stufe ist noch keine produktive Identitätsverwaltung: persistente Registrierung, einmalige kurzlebige Tokens, Rotation und sofortiger Entzug auf bestehenden Verbindungen folgen als zweiter Abschnitt. Statische Konfiguration erhält dadurch keine behauptete dynamische Widerrufsfähigkeit. Eine lokale Vertrauensänderung benötigt bis dahin Neustart.

Der anschließende Browservertrag verwendet zufällige opake Sitzungen, nur gehashte serverseitige Tokenreferenzen, feste absolute/Idlefristen, begrenzte Sitzungstabellen, Bindung an die aktuell geprüfte Identität und Secure/HttpOnly/SameSite-Strict-Hostcookies. Zustandsänderungen verlangen exakten HTTPS-Origin, Go-CrossOriginProtection und sitzungsgebundene CSRF-Prüfung; keine Token in URL/Argumenten. Sitzungen verfallen beim Neustart. Kein Browser-Schreibpfad wird vor den passenden Rollen-/CSRF-/Auditnachweisen freigegeben.

Secretmaterial bleibt außerhalb normaler Job-/Statusdaten in privaten Übergabepfaden. Verschlüsselung im Ruhezustand verlangt den tatsächlich qualifizierten LUKS-Dienstebereich; private Dateirechte allein werden nicht als Verschlüsselung beworben. Keine eigene Kryptografie-/Vaultformatengine. Persistenz, Marker-Negativtests, bereinigtes und gegen normale Operatoränderung geschütztes Audit sowie getrennte Recoverypflichten werden vor Aktivierung entsprechender Endpunkte konkretisiert.

## Sicherheitsbewertung

1. Schutzgüter: Identitäten, erlaubte Objekt-/Repositorygrenzen, Sitzungen, Secrets und Audit; vorhandene Sicherungspunkte bleiben unangetastet.
2. Grenzen: private Konfiguration/Controller, untrusted Browser/Agent, spätere Registrierungs-/Secretpfade und externe Backends. Die erste Stufe erweitert keine Netzwerk-/Rootrechte.
3. Fehler/Angriffe: Rollenbehauptung, fremde IDs, teilweise passende Archivberechtigung, ID-/Pfadmanipulation, Scrapereskalation, abgelaufene Bindung, wiederverwendetes Enrollment, Sessionfixierung und CSRF. Nur der tatsächlich implementierte Teil darf als geprüft gelten.
4. Minimalrechte: TLS-Prüfung pro Anfrage, explizite serverseitige Scopes und standardmäßige Verweigerung. Keine Keys, Pfade oder freie externe Befehle in Rollenparametern.
5. Datenerhalt: erste Integration ausschließlich lesend; Prune-/Restore-/Schreibfreigaben benötigen außerdem die fachlichen Schutzregeln, AP02-Locks und native Abnahme. Eine Rollenentscheidung allein erlaubt kein Löschen.
6. Recovery: weder Rolebinding noch Sitzung ersetzt Recoveryzugang. Rotation darf benötigte ältere Repositoryschlüssel nicht entfernen; AP20 bleibt erforderlich.
7. Alternativen: reine UI-Sichtbarkeit und clientseitig gelieferte Rollen verworfen. Ein externes IAM wäre zusätzliche Betriebsabhängigkeit; die gemeinsame interne Schnittstelle lässt später einen geprüften Adapter zu.
8. Restrisiken: statische Bindungen bis zum nächsten Abschnitt, keine produktive Registrierung/Secretablage/Sitzungsverwaltung in der ersten Stufe. Entzug, Backup-/Secretrecovery und unabhängige Sicherheitsabnahme bleiben blockierende Folgegates.

## Nachweise und Rückfall

Zuerst fehlschlagende Rollen-/Objekt-/Negativmatrix, dann echte mTLS-API-Prüfungen mit temporären SQLite-Jobs. Insbesondere beide Archivziele, fremde Quellen/Repositories, unbekannte Rollen/Aktionen, Scraper und direkte Requests prüfen. Bestehende Status-/Metrik-/TLS-Tests bleiben bestehen. Kein Schemawechsel im ersten Abschnitt. Beim Rückfall auf das vorige Binary werden die neuen Konfigurationsfelder strikt abgewiesen; alte ausdrücklich konfigurierte Status-/Scraperzugänge bleiben nutzbar. Produktrollen müssen dabei bewusst entfernt werden, nicht still herabgestuft.
