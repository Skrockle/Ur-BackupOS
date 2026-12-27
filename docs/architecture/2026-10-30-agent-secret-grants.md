# Gebundene verschlüsselte Agentenschlüsselübergabe

AP03/#13, AP04/#14, AP05/#15; SEC-003/006/008/011/016/017/018, REQ-CLIENT-001/002. Vorläufige Entscheidung vom 30. Oktober 2026, Projektentwicklung. Interner Controller-/Agentenbaustein, noch kein öffentlicher Secretendpunkt oder Produktstart.

## Entscheidung und Datenfluss

Ein Agent darf weder Vaultreferenz noch Empfängerschlüssel aus einem Netzwerkrequest wählen. Statt neuer unauditierter Datenbankfelder wird zunächst wie bei den bestehenden nativen Bindungen eine immutable private Konfigurationsregistrierung verwendet: Identity, Policy, Source, Repository, konkrete Vaultversion, age-X25519-Empfänger sowie native Repository-ID/Configdigest. Registrierung über gemeinsamen privaten Bundleowner, maximal 32 Einträge; je Identity genau ein Empfänger. Geladene Bindungen sind opake Go-Werte mit privaten Feldern, kein JSON-Eingabetyp. Verwerfen: frei gewählter Empfänger in HTTP und die Annahme, ein TLS-Zertifikat beweise automatisch eine age-Empfängerbindung.

Der gemeinsame Store/Vaultowner erhält einen bestehenden geschützten Claim, einen aktuell authentifizierten Agentfingerprint und eine geladene private Bindung. In derselben Transaktion: aktuelle Identität/Scope, laufender Backupclaim mit Token/Epoche/Lease/Locks, bereits persistierter Dispatch derselben Identity/Epoche, Policy und exakte Secretversion/Purpose prüfen. Nur restic-Passwort des eigenen Repositorys, keine Archiv-/S3- oder Vaultmasterkeys. Vault entschlüsseln, typisierte Ausführungshülle an den registrierten Empfänger mit bestehendem age verschlüsseln, unmittelbar vor Commit Identität/Claimfristen erneut prüfen und atomaren bestehenden Vaultaudit `secret.released` mit Agent/Job schreiben. Ausgabe erst nach erfolgreichem Auditcommit; Klartextpuffer bei jedem Pfad löschen.

Die Hülle enthält Job/Execution/Policy/Source/Repo/Agent, Leasefrist, Purpose und native Repo-ID/Configdigest, aber keinen Claimtoken/Ownerepoch/Vaultmasterkey. Agent entschlüsselt begrenzt mit eigenem Schlüssel, prüft die gesamte angebotene Bindung und die lokal erwartete Repositoryidentität, bevor er einen Passwortpuffer erhält. Die Hülle ist kein Backendabschluss und kein Ersatz für Quell-/Helper-/Pooladmission. age allein authentifiziert keinen Absender; späterer Transport muss die bestehende explizit authentifizierte Server-TLS-Verbindung verwenden.

## Sicherheitsprüfung und Betriebsgrenzen

Private Registrierung ist vertrauenswürdige gestoppte Provisionierung, keine neue Online-Adminaktion und keine eigenständige Netzwerkschnittstelle. Änderungen/Rotation der Registrierung müssen vor öffentlicher Aktivierung an den gemeinsamen auditierten Konfigurations-/Installationsowner angebunden werden; hier keine automatische Empfängerrotation. Zertifikatsrotation derselben Identity ändert den registrierten age-Empfänger nicht. Widerruf, Zertifikats-/Leaseablauf, Recovery, alte Epoche, fremder Dispatch oder voller Audit sperren. Eine historische Registrierung macht einen früheren Claim nicht wieder gültig.

Freigabe wird an der erfolgreichen Transaktion linearisiert. Ein bereits berechtigter Empfänger kann einen einmal erhaltenen Repositoryschlüssel behalten; TTL ist keine kryptografische Rücknahme. Deshalb bleiben frischer Repositorytransport-Widerruf, Append-only, Quoten und serverseitiger unabhängiger Commit Pflicht. Parent-/ServiceUID-Kompromittierung und falsche vertrauenswürdige Provisionierung werden nicht durch Dateirechte oder age gelöst. Plaintext nicht an HTTP/Logs/Dateien ausgeben; Source-Launcher bleibt ohne Vault-/age-Abhängigkeiten und erhält nur die begrenzte Lesepipe.

## Nachweise und Rückfall

Positiv: echte age-Übergabe nur an registrierten Empfänger, exakte Kontext-/Repo-Prüfung und tatsächliche native Sicherung/Restore mit daraus gewonnener Pipe. Negativ: nicht registrierter/fremder/revozierter Agent, fehlender oder fremder Dispatch, falscher Token/Epoche/Lease, falsche Policy/Repo/Purpose/Version/Empfänger, Replay gegen andere Ausführung, Korruption, Recovery und voller Audit. Registrierung nach Wiederöffnung unverändert, keine Überschreibung. Kein Schemawechsel; vorhandene Vault-/Dispatch-/Backupformate bleiben bestehen. Rückfall verwirft den Grant, erhält Vault und unbekannte Jobzustände; kein automatisches Unlock/Retry.

Netzwerkendpunkt, öffentliche Provisionierung, tatsächlicher Source-Jobowner mit Start-/Pool-/Helperqualifikation und unabhängiger Backendabschluss bleiben offen. Kein AP03/AP04/AP05-/v1-Abschluss aus diesem Baustein.

## Nachtrag 27. Dezember 2026: Frist zwischen Beobachtung und Freigabe erneuert (#13, #17)

Der Server erneuert die Frist eines laufenden Auftrags regelmäßig. Fiel eine Erneuerung zwischen die Beobachtung des Agenten und die Freigabe, trug die Hülle eine spätere Frist als beobachtet. Der Agent lehnte sie ab. Die Freigabe gibt es je Ausführung nur einmal, die Sicherung blieb deshalb hängen.

Die Prüfregel bleibt: Eine Hülle mit späterer Frist als beobachtet wird nicht geöffnet. Der Agent beobachtet jetzt bis zu fünf Sekunden über dieselbe mTLS-Verbindung weiter. Erst wenn dieselbe Ausführung mit einer späteren Frist bestätigt ist, prüft er die Hülle erneut. Jede andere Abweichung bleibt eine endgültige Ablehnung, und eine zweite Freigabe wird nie angefordert. Nachweis: `TestExecuteOpensGrantOfARenewedLeaseAfterObservingIt`.
