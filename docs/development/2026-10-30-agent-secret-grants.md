# Gebundene Übergabe vom Vault zum Agenten

AP03/#13, AP04/#14, AP05/#15; REQ-CLIENT-001/002, SEC-003/006/008/011/016/017/018. Entwicklungsnachweise auf **Rocky10 192.168.1.119**, keine Ausführung auf Labor-VM 192.168.1.173. [Entscheidung und Grenzen](../architecture/2026-10-30-agent-secret-grants.md).

`agentbinding` speichert höchstens 32 private immutable Registrierungen mit Identity/Policy/Source/Repo, konkreter Vaultversion, age-Empfänger und nativer Repositoryidentität. Ein Empfänger pro Identity, keine Überschreibung. Nur geladene Registrierungen erzeugen einen opaken gültigen Go-Bindingwert; JSON von einem Request kann keinen solchen Wert erzeugen. Dies ist interne gestoppte Konfiguration, noch keine neue Online-Provisionierung oder eigenständige Berechtigung.

`Store.SealAgentJobSecret` erweitert den gemeinsamen Vaultowner: frische Agentenidentität, aktuelle geschützte Backupexecution, derselbe persistierte Dispatch/Epoch/Scope, intakte nicht terminale Beobachtung, exakte Passwortversion/Purpose, Leseschlüssel und erfolgreicher atomarer Vaultaudit. Nach der Cryptoarbeit werden Claim und Zertifikatsfrist erneut geprüft. Der Audit nennt Agent und Job; Ciphertext wird erst nach erfolgreichem Commit zurückgegeben. Keine Jobzustands-, Lease-, Sperren- oder Erfolgsreferenzänderung. Bestehende interne Jobworker ohne Netzwerkfingerprint behalten ihren bisherigen Pfad.

Die age-Hülle enthält ausschließlich die begrenzte Passphrase und den konkreten Agent-/Offer-/Repositorykontext. Kein Claimtoken, Ownerepoch oder Vaultmasterkey. `agentgrant.Open` entschlüsselt und prüft sämtliche Kontextfelder und Fristen, bevor ein Passwortpuffer zurückgegeben wird. Der Launcher bleibt ohne age-/Vaultabhängigkeit und erhält ausschließlich die vorhandene Lesepipe. Entschlüsselung ersetzt keine authentifizierte Server-TLS-Verbindung; Netzwerktransport ist hier noch nicht aktiviert.

## Regressionen und Negativfälle

Zwei neue Tests schlugen zunächst fehl: terminales `awaiting_reconciliation` erlaubte noch die Übergabe, und der Recoverypfad schrieb noch einen Ablehnungs-Auditeintrag. Jetzt wird Recovery vor jeder Auditänderung gesperrt. Eine gemeinsame Beobachtungsprüfung wird beim Storeopen, bei Statusfortschritt und bei Secretfreigabe verwendet; terminale oder korrupt gespeicherte Zustände werden nicht übergangen. Die betroffenen Tests bestehen.

Weitere Fälle: falscher Token, abgelaufene Lease, fehlender Dispatch, falsche Epoche, fehlende Locks, Widerruf, verlorener Scope, beschädigte Beobachtung, fehlende Vaultversion, voller Audit und Neustart verweigern jeden Grant. Ciphertext lässt sich mit falschem Empfänger, anderem Agent/Job/Execution/Policy/Source/Repo, falscher nativer Repo-ID/Configdigest, abgelaufener Frist oder Korruption nicht in einen freigegebenen Klartextwert umwandeln. Zertifikatsrotation derselben Identity sperrt den alten Fingerprint; der neue verwendet weiterhin genau den zuvor registrierten age-Empfänger.

Gemeinsame age-Entschlüsselung verwirft nach Authentifizierungs-/Größenfehlern nicht nur die Ausgabe, sondern löscht auch einen eventuell bereits gelesenen Zwischenpuffer bestmöglich. Go-/Bibliothekskopien werden dadurch nicht als hardwaregeschützte Speicherlöschung behauptet.

## Tatsächlicher nativer Ablauf

Neuer nativer Test erzeugt einen wirklichen Store/Vault, getrennte Controller-/Agenten-age-Schlüssel, aufgenommene Agentenidentität, Claim und persistierten Dispatch. Registry verwendet die tatsächliche native Repo-ID und den SHA256 des nativen Configartefakts. Der gemeinsame Store erzeugt den Grant, ausschließlich der registrierte Agent öffnet ihn und speist daraus die Passwortpipe des tatsächlichen Source-Launcherprogramms. Die alternative ursprüngliche Testpasswortpipe wird bewusst mit einem falschen Passwort gefüllt; nur die Grantpipe wird weitergereicht.

Echte Sicherung der ganzen Quelle mit literalen Ausschlüssen, Restore in neues Ziel nach Umbenennen der Originalquelle, Manifestgleichheit und vollständiges `check --read-data` bestehen. Der Controllerclaim bleibt danach `running` und geschützt. Dies ist ausdrücklich kein aus Agentmeldung/Exitcode erfundener gemeinsamer Jobcommit. Der vorhandene gemeinsame Backend-/Receiptowner muss diesen nächsten Schritt unabhängig ausführen.

## Ausgeführte Abschlussprüfungen

Go 1.27.3: `go test ./...`, vollständiges `go test -race ./...`, `go vet ./...` sowie Windows/amd64- und Darwin/arm64-Cross-Builds bestanden. [Vollständiger Go-Racepaketnachweis](evidence/2026-10-30-agent-grant-race.txt), [erneute fokussierte Bindungs-/Vault-/Kontext-/Rotationsprüfungen](evidence/2026-10-30-agent-grant-focused.txt).

Der neue native Grant-/Passwortpipe-/Restorefall besteht mit dem zuvor geprüften normalen Source-Launcherbuild: [6,378 s einschließlich Race-Harness](evidence/2026-10-30-agent-grant-native.txt). Zusätzlich die gesamte native Matrix mit beiden fixierten restic-/rest-server-Programmen und dem separat Race-gebauten Source-Launcher erneut bestanden: [206,034 s](evidence/2026-10-30-agent-grant-full-native.txt). Die exakten Launcher-/Enginebuilds bleiben die im [Launcherbericht](2026-10-30-source-launcher.md) dokumentierten Programme; die neue Vault-/Grantlogik läuft im instrumentierten aktuellen Go-Testprozess. Kein neuer ausgelieferter oder signierter Produktbuild daraus.

Die lokale Abhängigkeitsprüfung bestätigt weiterhin, dass der Source-Launcher weder state/server/PKI/Vault/Agentgrant noch age/SQLite importiert. Registrierungen und Envelopeformate ändern das Controllerschema 9 nicht. Die Tests schreiben nur neue private synthetische Ressourcen; kein Hostgerät, Freeze, Sleep/Poweroff, Cloudziel oder Kostenparameter wurde verändert.

## Verbleibende Produktgates

Noch kein HTTP-Secretendpunkt, keine Auswahl von Empfängern/Secrets aus Browser- oder Agentenrequests und keine automatische Empfängerrotation. Private Registrierung muss vor Produktaktivierung in gemeinsame auditiert provisionierte Konfiguration, Update und Recovery aufgenommen werden. Vollständige Quell-/Pool-/Helperadmission, dauerhafte Job-/Backendreceiptkette und Produktbedienung folgen weiterhin.

Privilegierter unabhängiger Freeze-/Snapshothelper, tatsächlicher Thaw/Mount-/Metadaten-/Neustart-/Plattformnachweis, separate VM, Betriebs-/Sicherheitsabnahmen und die übrigen v1-Gates bleiben offen. TTL kann einen bereits erhaltenen Repositoryschlüssel nicht kryptografisch zurückholen; frischer Transportwiderruf/Append-only/Quoten und unabhängiger Servercommit bleiben notwendig. Kein AP03/AP04/AP05- oder v1-Abschluss aus diesem Baustein.
