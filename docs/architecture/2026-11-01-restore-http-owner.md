# mTLS-API für explizit konfigurierte Restorejobs

1. November 2026, #17/#14. Vorläufige Entwicklungsentscheidung. REQ-ARCH-002, REQ-RESTORE-001/002; SEC-006/008/011/016/020.

## Kontext und Entscheidung

Der private Serverjobowner und der gemeinsame State-Vorschau-/Anlageowner sind qualifiziert, bisher fehlt der externe Auftragszugang. Bei ausdrücklich provisioniertem automatischem Restoreprofil werden zwei feste mTLS-JSON-Routen ergänzt: POST /api/v1/restores/preview und POST /api/v1/restores. Ohne automatisches Profil bleiben sie gesperrt. Vorschau nimmt nur point_job_id, destination_id und paths; Anlage zusätzlich id als Idempotenzschlüssel. Keine Policy, Referenz, Root, Digest, freien Engineoptionen oder Überschreibfreigabe. Einzelne native Kataloglese-/Secretendpunkte werden nicht eingeführt.

## Sicherheitsprüfung und Datenfluss

Aktuelles mTLS-Principal am vorhandenen Serverauthowner; nachfolgend frische transaktionale Stateprüfung. Die Bindung wird nur aus kopierten Runtimepins gewählt, die Pointpolicy aus dem vorhandenen Store gelesen. State prüft unabhängig erneut Point/Scope/Root; Metadatenableitung im Handler erteilt keine Autorität. Mehrere Policies derselben Ziel-ID sind zulässig, aber nur die passende konfigurierte Policy. Der vorhandene strenge JSON-Transportparser wird geteilt: POST, exakter Content-Type, kein Origin/Fetchkontext, keine Query-/RawPathvarianten, begrenzter Body, keine unbekannten/doppelten Felder. Browserformulare verwenden später ihren eigenen vorhandenen Session-/CSRFowner; Cookies oder CORS sind hier kein Zugang.

Nur explizite automatische private Restoreprofile nehmen Aufträge an, nur manifestgebundene Auswahlfähigkeit. Whole-Root-Profil verweigert Teilpfade vor Queue, kein Fallback. Neue isolierte Ziele bleiben verpflichtend. Vorschau ist reine Metadatenbeobachtung, native Existenzprüfung erst im Runner. Anlage delegiert an CreateRestoreSelection und den bestehenden atomaren CreateRestoreRequest-Owner. Wiederholung derselben ID/Absicht bleibt derselbe Auftrag; Ungewissheit nie mit neuer ID automatisch wiederholen. Antwort enthält nur opake Auftrags-ID und Statusort, keine privaten Bindungsdaten. Falsche/fehlende Objekte bleiben einheitlich verborgen. Recovery sperrt Mutationen über bestehende globale und Statebarrieren. Aufträge/Locks/Ziele über gemeinsamen Owner schließen; kein zweiter Runner oder Secretpfad.

Schutzgüter: gesunde Kopien, Restoreinhalt, Schlüssel, Identitäten, Controllerzustand. Angreifer/Fehler: untrusted Requests, widerrufene Identitäten, Scopewechsel, Roottausch, übergroße/mehrdeutige Eingaben, verlorene Antwort und Neustart. TLS-/Vault-/Target-/Launcherrechte bleiben unverändert. Keine Originaldateien überschreiben, keine Hooks, Hostgeräte, Cloud-, Power- oder Kostenaktion. Vollständige Plattform-/ACL-/Mount-/Medienqualifikation und unabhängiger Sicherheitsreview bleiben Produktgates, keine globale Freigabe aus dem Entwicklungszugang.

## Ausführung und Nachweis

Geteilten JSONparser extrahieren ohne Änderung des Identitätsdenialowners; private Zielpins im bestehenden Serverjobservice halten. Transport-/Rechte-/Negativtests und echte mTLS-Probe: Vorschau ohne Seiteneffekt, API-Anlage, idempotenter Retry, vollständiger selektiver Restore ohne Originalquelle, unabhängiger Inhalts-/Metadatenvergleich, Serverneustart/Recovery. Parser, disabled/manual/Whole-Root und fremde Ziele negativ. Go/Vet/Race und CI; Browserablauf gesondert prüfen.

Keine DB-/Runtimeformatmigration. Fehlende/abweichende Profile verweigern Start. Bei unklarem Prozess-/Recoveryzustand vorhandene Locks/Ziele beibehalten. Entfernen der Routen ändert keine gespeicherten Absichten oder Kopien; private Konfiguration nicht still umschreiben.
