# AP03: Rollen und lesender Jobzugriff — Teilstand

[Issue #13](https://github.com/Skrockle/Ur-BackupOS/issues/13), [Plan](../superpowers/plans/2026-10-27-identities-and-access.md), [Sicherheitsentscheidung](../architecture/2026-10-27-access-control.md). Noch keine vollständige Identitäts-/Secretverwaltung oder Produktfreigabe.

Fortschreibung: [Schema 3 und verwaltete Zertifikatsbindungen](2026-10-27-managed-identities.md) ergänzen diesen ersten Teilstand um native Aufnahme/Rotation, Laufzeitwiderruf und begrenztes Audit. Browser-Schreibpfade und eigene CA-Ausstellung bleiben offen.

## Private Entwicklungsbindungen

Die bestehende private JSON-Serverkonfiguration akzeptiert zusätzlich `administrator`, `backupoperator` und `auditor`. Menschliche Bindungen benötigen eine eindeutige ID; Operatoren und Prüfer zusätzlich explizite `source_ids` und `repository_ids`. Jede Liste enthält höchstens 64 eindeutige syntaktisch gültige Metadatenkennungen. Administratoren haben globalen Bereich und dürfen daher keine missverständlich ignorierten Teilbereiche angeben. Die vorhandenen Rollen `status` und `metrics` behalten ihre bisherigen Rechte; sie bekommen keine Objektzugriffe.

Beispiel einer zusätzlichen Bindung unter `clients` (Fingerprint durch den tatsächlich vertrauten Zertifikatsfingerprint ersetzen):

```json
{
  "fingerprint_sha256": "<64 kleine Hexzeichen des vertrauten Clientzertifikats>",
  "id": "operator-1",
  "role": "backupoperator",
  "source_ids": ["source-1"],
  "repository_ids": ["primary-1", "usb-a"]
}
```

Die Einträge werden beim Start kopiert und geprüft. Nachträgliches Ändern eines aufrufenden Go-Konfigurationsslices erweitert keine Rechte. Die JSON-Datei bleibt privat und auf 16 KiB begrenzt; höchstens 32 Zertifikatsbindungen. Keine CA allein berechtigt irgendein beliebiges Clientzertifikat. Ablauf und aktuelle Vertrauensbindung werden pro Anfrage geprüft; Zertifikatsrotation und dynamischer Entzug folgen im noch offenen Teil von AP03. Konfigurationsänderungen benötigen hier Neustart.

## Tatsächlicher API-Anschluss

`GET /api/v1/jobs/<id>` liefert den gespeicherten Metadatenstatus eines vorhandenen Jobs. Der Server löst die Policy aus einem konsistenten SQLite-Snapshot auf und prüft Quelle, Primärrepository und bei Archivkopien zusätzlich das Archivziel. Administratoren lesen alle gültigen Jobs; Operatoren/Prüfer nur vollständig zugewiesene Objekte. Eine fremde Quelle oder ein einziges fehlendes Repository verhindert den Zugriff. Die gemeinsame Rollenentscheidung schützt auch die spätere Verwendung von Backup-/Restore-/Wartungsrechten; fachliche Lösch-/Restorefreigaben werden dadurch nicht ersetzt.

Fremde/nicht vorhandene IDs erhalten denselben allgemeinen 404-Fehler. Rollen-/Ressourcenbehauptungen in Requestheadern haben keine Wirkung. Queryparameter, Bodies, Schreibmethoden und kodierte Pfad-Aliase werden abgewiesen. Der Metrikzugang bleibt getrennt; Statussummen zeigen weiterhin keine Kennungen. Die Antwort enthält keine Tokens, Schlüssel, Pfade oder Backendquittungen und trägt `Cache-Control: no-store`. `/readyz` bleibt 503; es wird kein Backendauftrag ausgeführt.

## Interner Browservertrag

`access.Sessions` implementiert Sitzungen als vorbereitete gemeinsame Go-Schnittstelle. Der Aufrufer muss davor die aktuell gültige vertrauenswürdige Identität einschließlich CA/Entzug prüfen und anschließend die Rollen-/Objektentscheidung treffen. Die Sitzung ist an genau diesen Zertifikatsfingerprint gebunden. Maximal 128 Sessions und vier pro Zertifikat; 30 Minuten absolut, fünf Minuten ohne Aktivität, zusätzlich Zertifikatsablauf. Uhrrollback lässt alte Sitzungen nicht still weiterlaufen. Neustart verwirft alle Sitzungen.

Session- und CSRF-Token sind jeweils 256 zufällige Bits; in der Tabelle werden nur ihre SHA-256-Hashes gehalten. Cookies verwenden `__Host-urbackupos-session`, Secure, HttpOnly, SameSite=Strict, Path=/ und kein Domainattribut. Zustandsänderungen benötigen exakten HTTPS-Origin/Host, Go-CrossOriginProtection sowie einen sitzungsgebundenen CSRF-Header. Doppelte Origin-/CSRF-/Fetch-Header und Sitzungscookies, Querytoken und mutierende GETs werden verweigert. Logout invalidiert die Sitzung; Aktivität verlängert keine absolute Frist. [Primärquelle zum Go-CrossOrigin-Vertrag](https://github.com/golang/go/blob/master/src/net/http/csrf.go).

Dieser Vertrag ist noch nicht als öffentlicher Browser-Login-/Schreibpfad aktiviert. Seine HTTP-Requesttests verwenden synthetischen verifizerten TLS-Zustand. Echte mTLS-Netzwerktests betreffen bisher den lesenden Jobzugriff. Persistentes Enrollment, einmalige Registrierung, Rotation, Entzug auf bestehenden Verbindungen, Secretablage/-übergabe und geschütztes bereinigtes Audit bleiben in #13 offen. Eine rein private Datei wäre noch kein Verschlüsselungsnachweis für den Dienstebereich.

## Tests und Nachweisstufe

Go 1.27.3/Linux amd64: `gofmt`, `go test -count=1 ./...`, `go vet ./...` und `git diff --check` bestanden. Neue APIs zuerst RED → GREEN; doppelte Bindungs-ID, fehlendes Archivziel und mehrdeutige Fetchmetadaten durch funktionale Negativtests abgesichert. Echte temporäre SQLite und mTLS-HTTP-Zugriffe prüfen direkte API-Rechte, beide Archivziele, fremde Quellen/Repositories und wirkungslose Rollenheader. Keine Produktdaten oder realen Schlüssel verwendet.

Sitzungsprüfungen decken Herkunft, TLS-/Zertifikatsbindung, Cookieattribute, Fristen/Uhrrollback, Logout, doppelte Header/Cookies, CSRF-Verwechslung und nebenläufige Quoten ab. Fristen verwenden verstrichene Prozesszeit und Uhrzeit; die Zertifikatsfrist bewahrt den monotonen Prozessbezug. Öffentliche Methoden nehmen keine fremde Uhrzeit an und erfassen ihre eigene Zeit innerhalb der Sitzungssperre. Überholende Anfragen können weder Aktivität zurücksetzen noch gültige Sitzungen verwerfen; ein wartender Login entfernt keine neueren Sessions. Separate Regressionstests dafür jeweils RED → GREEN und 32 parallele öffentliche Requests geprüft. Zeitwertinjektion bleibt paketprivate Testhilfe. Keine Änderung der VM-Uhr und kein physischer Standby-/Resume-Test.

Finaler Code: [590d9d2](https://github.com/Skrockle/Ur-BackupOS/commit/590d9d2a6c171f6e8a020826da2eb2fd3223a3ab), [CI 40491060368](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40491060368). Alle acht Jobs sind erfolgreich: Unit-Tests/Vet auf Linux/Windows/macOS, Race auf Linux/macOS, Format/Fuzz, Advisoryscan, Cross-Builds, Gate und bestehender Entwicklungspublisher. Windows-Stateintegration bleibt übersprungen und unqualifiziert. Der lokale Serverbuild meldet diesen Commit mit `modified=false`.

Native Identitäts-/Secret-/Recovery- und unabhängige Sicherheitsabnahme bleiben erforderlich; #13 ist offen. Insbesondere kein öffentlicher Browser-Schreibpfad, dynamischer Zertifikatsentzug oder Secret-Vault aus diesen Teiltests ableiten.
