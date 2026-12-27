# AP03: Persistente Zertifikatsbindungen und Agentenaufnahme

Status: begrenzte Entwicklungsentscheidung, keine Produktfreigabe. SEC-004–008/011/019/020/022, REQ-CLIENT-001/REQ-UI-002/REQ-OPS-003. Ergänzt den [ersten Zugriffsvertrag](2026-10-27-access-control.md); verantwortliche Projektentwicklung, unabhängige Sicherheitsabnahme bleibt erforderlich.

## Entscheidung

Schema 3 ergänzt Identitäten, FK-gebundene Quellen-/Repositoryrechte, Zertifikatsbindungen, gehashte einmalige Einladungen und bereinigte Auditdaten. Migration von 1 oder 2 ausschließlich ausdrücklich und nach geprüfter nativer Vorherkopie. Bestehende Jobdaten und Schutzlocks bleiben erhalten; keine automatische Migration beim Serverstart.

Die erste Aufnahme verwendet bereits von der ausdrücklich konfigurierten Client-CA ausgestellte Zertifikate. Go `crypto/x509` prüft Kette, Gültigkeit und das eingeschränkte Clientprofil. Noch keine Online-CA, kein automatischer CSR-Aussteller und keine neuen CA-Schlüssel im Netzwerkdienst. Eigene Zertifikatsausstellung und deren Schlüsselrettung bleiben offen. Zertifikatsmaterial ist öffentlich; private Clientschlüssel bleiben am Client.

Der lokale Zustandsbesitzer bereitet Identität, Bereiche und konkreten Zertifikatsfingerprint vor. Ein 256-Bit-Token gilt höchstens zehn Minuten und nicht länger als das gepinnte Zertifikat, wird nur als SHA-256-Hash gespeichert und nur in eine neue private Datei ausgegeben. Keine Tokenargumente oder Klartextausgabe im Terminal. Der Agent weist auf dem vorhandenen TLS-Listener den Besitz des passenden privaten Schlüssels nach und verbraucht das Token atomar. Eine Tokenwiederholung oder ein fremdes Zertifikat erteilt keine Rechte.

Optionaler Verwaltungsmodus für Agentenaufnahme: TLS verlangt weiterhin ein CA-geprüftes Clientzertifikat. Ein noch nicht registrierter CA-Client darf lediglich den begrenzten Aufnahmeendpunkt mit passendem Token benutzen. Ohne den Modus bleibt die vorhandene Handshake-Fingerprintprüfung bestehen. Statische Bootstrapbindungen dürfen weder ID noch Fingerprint mit verwalteten Einträgen teilen. Ein Datenbankfehler erzeugt keinen Rückfall auf statische Rechte für eine verwaltete Identität.

Die Rolle `agent` ist auf genau eine Quelle und ein Repository begrenzt und liest nur eigene Objekte/Identität. Keine globalen Status-, Monitoring-, Operator-, Lösch- oder Administratorrechte. Aktive/pending Agenten teilen weder Quelle noch Repository mit einem anderen aktiven/pending Agenten. Quell-/Backendqualifikation ist davon unabhängig.

Rotation: der bereits registrierte Agent bereitet eine fünfminütige Einladung für sein neues CA-geprüftes Zertifikat vor. Erst der TLS-Besitznachweis mit dem neuen Zertifikat verbraucht sie; neue Bindung und Entzug der alten Bindung werden zusammen committed. Bis dahin bleibt die alte Bindung unverändert. Bei Antwortverlust kann der Client mit seinem neuen Zertifikat den eigenen Identitätsstatus prüfen. Keine automatische Rückkehr zum alten Zertifikat nach bestätigter Rotation. Der lokale Controller oder ein erneut geprüfter nativer Administrator kann eine Identität dauerhaft widerrufen; jede HTTP-Anfrage prüft den aktuellen Store, auch auf bestehenden TLS-Verbindungen.

Grenzen: 256 Identitäten; die übrigen stehen in [Protokolle reichen zehn Jahre](2026-12-27-ledger-limits.md). Verbrauchte/abgelaufene Tokens und widerrufene Identitäten werden nicht still gelöscht oder wiederverwendet. Unbekannte/fehlgeschlagene Aufnahme wird in einem begrenzten aggregierten Ablehnungszähler erfasst. Audit enthält nur validierte Kennungen, feste Aktionen und Zeiten. Ein Widerruf wird zusätzlich mit Zeitpunkt und geprüftem Actor in der Identität gespeichert und bleibt auch bei gefülltem Ereignisledger möglich. Datenbank-/Datenträgerfehler bestätigen niemals eine erfolgreiche Änderung.

## Sicherheitsprüfung

1. Schutzgüter: Identitäts-/Repositorygrenzen, Widerrufe, Token, aktive Joblocks und Audit. Keine Backupdaten oder Repositoryschlüssel werden verändert.
2. Vertrauensgrenzen: lokaler Zustandsbesitzer, private Konfiguration, geprüfte Client-CA, untrusted Agenten-/HTTP-Berichte, SQLite. Netzwerkanfragen dürfen keine Rolle/Bereiche bestimmen.
3. Fehler/Angriffe: Tokenreplay/-diebstahl, falsches Zertifikat, Rolleneskalation, abgelaufene Bindung, konkurrierende Aufnahme, Crash/Antwortverlust, alte Steuerkopie und voller Auditbereich. Körper/Methoden/Typen/Anzahl strikt begrenzen; Browserherkunft wird an Agentenschreibpfaden abgewiesen.
4. Rechte/Secrets: Go-Standardkryptografie und bestehende private Dateien/Locks. Keine privaten Zertifikatsschlüssel in SQLite oder Antworten, keine freien Befehle. Zertifikatsvalidierung ist keine selbst entwickelte Kryptografie.
5. Dauerhaftigkeit: Rollen, Rechte, Verbrauch, Bindungen und akzeptierte Auditereignisse gemeinsam atomar. Widerruf ist endgültig. Ein volles Audit darf nicht still Identitätsrechte wiederherstellen; eigener Widerrufsdatensatz bleibt erhalten.
6. Recovery: eine alte Datenbankkopie kann alte Rechte enthalten und darf nicht ungeprüft produktiv als Identitätsautorität starten. Externes Widerrufsinventar/Recovery-Quarantäne und geschützte CA-/Secretrettung bleiben notwendige AP20/AP21-Folgeabnahmen. Keine automatische Produktionswiederaufnahme aus Tests ableiten.
7. Alternativen: reines Fingerprint-Array reicht für Laufzeitwiderruf nicht; ungebundene Bearertokens und vom Client vorgegebene Rollen verworfen. Vorläufige CA-Ausstellung aus einem bestehenden externen Provisionierungsweg hält Signaturschlüssel aus dem neuen Netzwerkpfad.
8. Restrisiken: Online-CA, Browseradministration, Secret-Vault, externe Audit-/Widerrufsrettung und physische Fehlerqualifikation sind offen. Der optionale Verwaltungsmodus bleibt Entwicklungspfad mit synthetischen Tests und nicht produktionsfreigegeben.

## Nachweise

Echte SQLite und synthetisch erzeugte Zertifikate: explizite Migration/Backup/Rollback, Restart/Prozessabbruch, Tokenreplay/Parallelität/Marker, FK-/Bereichsfehler, Rotation und Auditgrenzen. Echte mTLS-Anfragen: CA-Prüfung, isolierte Agentenrechte sowie Widerruf/Rotation auf wiederverwendeter TCP/TLS-Verbindung. Bestehende read-only Status-/Scraperregeln, Go-Gesamttests, Vet und native CI/Race beibehalten. Schema-3-Bestände sind mit älteren Binaries inkompatibel; kein automatischer Rückfall auf die Vorherkopie.
