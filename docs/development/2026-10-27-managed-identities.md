# AP03: Persistente Aufnahme, Rotation und Widerruf

Dieser Abschnitt dokumentiert die Identitätsbasis ab Schema 3. Der aktuelle [Vault-Abschnitt](2026-10-27-vault.md) erweitert den gemeinsamen Zustand ausdrücklich auf Schema 4; vorhandene Zustände benötigen die geprüfte Migration.

[Issue #13](https://github.com/Skrockle/Ur-BackupOS/issues/13), [Entscheidung mit Sicherheitsprüfung](../architecture/2026-10-27-persistent-identities.md), [Arbeitsplan](../superpowers/plans/2026-10-27-identities-and-access.md). Dies ist eine begrenzte Entwicklungsintegration, keine Freigabe eines produktiven Identitäts-/Backupdiensts.

## Schema und Vertrauensgrenze

Neue Bestände verwenden Schema 3. Vorhandenes Schema 1 oder 2 muss ausdrücklich mit dem neuen Binary migriert werden; keine automatische Änderung beim Start:

```sh
.build/urbackupos-server state-migrate \
  --dir /absolute/private/existing-state \
  --backup /absolute/private/new-before-schema-3
```

Der Server muss für lokale Zustandsbefehle beendet sein. Die native Vorherkopie behält das ursprüngliche Schema. Tabellenanlage, Token-/Auditgrundlage und Versionswechsel werden gemeinsam geprüft und committed. Jobzustände und Sperren bleiben erhalten. Aktive Jobs gehen erst beim anschließenden regulären Öffnen in Abgleich. Eine alte Zustandskopie kann alte Identitätsrechte enthalten: sie darf ohne externen Widerrufs-/Recoveryabgleich nicht wieder produktiv zur Vertrauensautorität werden. Diese Quarantäne-/Rettungsabnahme bleibt AP20/AP21 offen. Alte Binaries öffnen Schema 3 nicht.

`managed_identities: true` aktiviert in der privaten Serverkonfiguration den neuen Aufnahme-/Rotations-/Widerrufspfad und benötigt `state_dir`. Ohne die Option bleibt die bisherige strenge Handshake-Fingerprintliste bestehen. Mit der Option verlangt TLS weiterhin ein CA-geprüftes Clientzertifikat; ein unbekannter CA-Client erhält zunächst keine Anwendungsrechte und darf nur eine passende Einladung verbrauchen. Keine anonyme TLS-Ausnahme, weitere Listener oder abgeschaltete Zertifikatsprüfung.

Statische Bootstrapbindungen und verwaltete Identitäten dürfen weder ID noch Zertifikatsfingerprint teilen. Auch vorbereitete Einladungen werden geprüft. Rotation auf ein Bootstrapzertifikat wird bereits vor Speicherung abgewiesen. `local-admin` ist für lokale Auditaktionen reserviert und als Identitätsname ausgeschlossen. Datenbankfehler erzeugen keine Ersatzberechtigung.

## Einladung vorbereiten

Diese Stufe verwendet **bereits ausgestellte Zertifikate der konfigurierten Client-CA**. Der folgende [Offline-PKI-Abschnitt](2026-10-27-offline-pki.md) ergänzt inzwischen lokale CA-/CSR-Ausstellung und verschlüsselte Schlüsseldateien. Automatischer Zertifikatsbetrieb und vollständige Schlüsselrettung sind weiterhin offen. Private Clientschlüssel verlassen den Client nicht und werden nicht in SQLite gespeichert. Das verwaltete Clientprofil verlangt ausschließlich ClientAuth, digitale Signatur, höchstens 24 Stunden Zertifikatslaufzeit und erlaubte Schlüsselgrößen/-kurven; CA-, Any-EKU-, Server-/Mischprofil, unbekannte CA und ungültige Zeiten werden abgewiesen. Geprüft wird der signierte DER-Inhalt.

Eine private Anfrage-JSON, zum Beispiel:

```json
{
  "id": "agent-1",
  "role": "agent",
  "source_ids": ["source-1"],
  "repository_ids": ["repository-source-1"],
  "certificate_file": "/absolute/public/agent-chain.pem"
}
```

Quelle und logisches Zielrepository müssen in der Verwaltungsdatenbank bestehen. Ein Agent besitzt genau eine Quelle und ein Repository; aktive/wartende Agenten teilen diese nicht. Physischer Speicher darf später mehrere getrennte Hostrepositories tragen; die Kennungen sind keine Gerätepfade. Geräte-, restic- und Quellqualifikation bleiben separate Aufgaben.

```sh
.build/urbackupos-server identity-invite \
  --config /absolute/private/server.json \
  --request /absolute/private/invite.json \
  --token-out /absolute/private/new-token
```

Der Tokenwert steht ausschließlich in der neuen 0600-Datei, nie in Argumenten oder Erfolgsausgabe. Das Token gilt höchstens zehn Minuten und nie länger als das gepinnte Zertifikat. Im Store liegt nur sein Hash. Bestehende Dateien werden nicht ersetzt. Bei Exportfehler kann eine noch unbenutzbare wartende Einladung bis zum Ablauf verbleiben; kein erfolgreicher Export wird bestätigt. Der lokale Besitzer kann sie durch endgültigen Widerruf sperren und nötigenfalls eine neue Identitätskennung verwenden.

## Native HTTPS-Endpunkte

Diese sind für native mTLS-Clients bestimmt. Schreibaufrufe verlangen POST, exakt `Content-Type: application/json`, höchstens 16 KiB, keine Queryparameter/Pfadaliase, keine Browser-Origin-/Fetchheader und keine unbekannten/doppelten JSON-Felder. Dies aktiviert noch keinen Browser-Login oder Browser-Schreibpfad. TLS-Schlüsselbesitz und serverseitige Rechte bleiben erforderlich; Cookies ersetzen sie nicht.

| Endpunkt | Anfrage / Verhalten |
| --- | --- |
| `POST /api/v1/identities/enroll` | JSON mit genau `token`. Das live geprüfte TLS-Zertifikat bestimmt den Fingerprint. Aufnahme und Tokenverbrauch sind atomar; Replay und fremdes Zertifikat scheitern. Erfolg liefert ID/Rolle. |
| `GET /api/v1/identity` | Authentifizierte Agenten/menschliche Rollen lesen nur ihre eigene ID/Rolle; kein Token-/Schlüsselexport. |
| `POST /api/v1/identities/rotate` | Nur registrierte Agenten, JSON `certificate_pem` mit neuer öffentlicher Zertifikatskette. Liefert über TLS eine einmalige Einladung, maximal fünf Minuten und höchstens bis zum Ablauf des alten/neuen Zertifikats. Die alte Bindung bleibt zunächst aktiv. |
| `POST /api/v1/identities/enroll` mit neuer Zertifikatsbindung | Der neue TLS-Schlüsselbesitz verbraucht die Rotationseinladung. Neue Bindung und Entzug der alten Bindung werden zusammen committed. |
| `POST /api/v1/identities/revoke` | Ausschließlich Administratoren, JSON mit genau `id`. Der tatsächliche Actor stammt aus der geprüften Identität. Verwaltete Administratorrechte werden zusätzlich innerhalb derselben Transaktion erneut geprüft. |

Nach verlorener Antwort prüft der Agent mit seinem neuen Zertifikat den eigenen Identitätsstatus. Ein verbrauchtes Token wird nicht wieder freigeschaltet. Rotation/Widerruf greifen bei der nächsten Anfrage auch auf bereits offenen Keep-alive-/TLS-Verbindungen. Bereits vor dem Widerruf autorisierte laufende Anfragen werden nicht rückwirkend als ungeprüft behandelt. Repositorypasswörter und native Backendrechte sind hier noch nicht angebunden.

Die Agentrolle liest ausschließlich vollständig zugewiesene Jobobjekte und eigene Identität. Keine globalen Status-/Monitoring-/Operator-/Lösch-/Administrationsrechte. Die bisherigen Scraper erhalten keine neuen Schreibrechte.

## Lokaler Widerruf und bereinigtes Audit

```sh
.build/urbackupos-server identity-revoke \
  --dir /absolute/private/existing-state --id agent-1

.build/urbackupos-server identity-audit \
  --dir /absolute/private/existing-state
```

Lokale Befehle benötigen den exklusiven Controllerlock; während laufendem Server steht der oben beschriebene administrative HTTPS-Endpunkt bereit. Widerruf ist dauerhaft, wiederholbarer Widerruf erzeugt keine Reaktivierung. Ausgabe/Audit enthalten validierte Kennungen, feste Aktionen und Zeiten, keine Tokens, privaten Schlüssel, CSR-/Requesttexte oder CA-Geheimnisse. Nicht registrierte/abgewiesene Protokollversuche werden begrenzt aggregiert gezählt; das ist noch kein vollständiges externes, personenbezogenes Forensikprotokoll.

Grenzen: 256 Identitäten; Ausweise, Einladungen und Ereignisse nach [Protokolle reichen zehn Jahre](../architecture/2026-12-27-ledger-limits.md). Historische/abgelaufene Zeilen werden nicht automatisch gelöscht oder wiederverwendet. Voller Ereignisbereich blockiert neue Aufnahme/Rotation. Widerruf bleibt möglich und hält Actor/Zeitpunkt zusätzlich dauerhaft im Identitätsdatensatz fest; dieser Datensatz wird im Auditexport mit ausgegeben. Echte Datenträgerfehler bestätigen keinen Commit. Auditrotation, externe Ablage, Reserven und vollständige Wiederherstellungsqualifikation bleiben offen.

## Tatsächliche Nachweise

Go 1.27.3, Linux amd64, ausschließlich temporäre SQLite und synthetisch erzeugte Zertifikate. Neue Store-/Server-APIs zuerst RED → GREEN. Funktionale Regressionen unter anderem für Rotation auf Bootstrapzertifikat, native Administratorfreigabe und zu lange Einladungsfrist. Lokale Gesamttests, Vet und Formatierung bestehen; nativer CI-/Raceabschluss ist unten belegt.

Geprüft: ein Gewinner bei paralleler Aufnahme, Tokenreplay/Expiry, Agentenisolierung, Rollen-/Fingerprintkollisionen, CA-/Profil-/Zeitfehler, manipulierte ungesignierte Zertifikatsfelder, unbekannte/doppelte/überlange JSON-Felder, Browserherkunft, Markerfreiheit von Datei-/CLI-/Auditpfaden, Schema 1→3 und 2→3, native Vorherkopie, Job-/Locks-Erhalt und separater abrupt beendeter Migrationsprozess vor Commit. Auditfehler rollen Aufnahme und Tokenverbrauch gemeinsam zurück. Voller Auditbereich verhindert Widerruf nicht. Verwaltete Administratoren verlieren auch Schreibbefugnis nach Entzug.

Die reale mTLS-HTTP-Prüfung weist dieselben TCP/TLS-Verbindungen vor und nach Aufnahme, Rotation und Widerruf nach. Keine Behauptung eines physischen Stromausfalls, einer Windows-Statefreigabe oder vollständigen CA-/Secretrettung. Lokale Zertifikatsausstellung und verschlüsselte Dateien wurden im folgenden [Offline-PKI-Abschnitt](2026-10-27-offline-pki.md) ergänzt. #13 bleibt offen für vollständigen Secret-Vault, Audit-/Recovery- und Browseranbindung. `/readyz` bleibt 503 und `backup_ready=false`.

[Implementierung 30a9f55](https://github.com/Skrockle/Ur-BackupOS/commit/30a9f55e0b711ba6655d221b146582ddf98b220a), [CI 40526562199](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40526562199): alle acht Jobs erfolgreich, einschließlich Unit-Tests/Vet auf Linux/Windows/macOS, Race auf Linux/macOS, Format/Fuzz, Advisoryscan, Cross-Builds, Gate und bestehendem Entwicklungspublisher. Windows-Stateintegration bleibt übersprungen/unqualifiziert. Der native Serverbuild meldet diesen Commit mit `modified=false`. Der Publisher verteilt weiterhin nur Checker/Updater.
