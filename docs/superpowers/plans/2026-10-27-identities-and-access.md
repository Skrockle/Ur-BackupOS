# AP03 / #13: Identitäts- und Berechtigungsarbeit

## Teilplan: Claimprüfung im gemeinsamen Vault-Owner (Gitea #6)

- Ziel: Jobaufrufe bereits im gemeinsamen Vault-Owner transaktional an einen aktuellen Claim und seine Locks binden. Die vorhandenen fachlichen Scope-, Dispatch- und Abschlussprüfungen bleiben erforderlich; keine neue öffentliche Schnittstelle oder Schemaänderung.
- Anforderungen/Sicherheit: REQ-CLIENT-001, REQ-UI-002, REQ-OPS-003; SEC-005/008/019. Gefälschte, abgelaufene oder nicht mehr geschützte Claims dürfen den Operationscallback nicht erreichen. Verweigerungen bleiben wie bisher begrenzt und bereinigt auditiert; keine Secretwerte in Belegen.
- Ausführung/Nachweise: gemeinsame `vaultActor`-Authentifizierung und vorhandenes `checkedClaim` in derselben Transaktion verwenden; Regressionen für gültige, gefälschte, abgelaufene und locklose Claims vor der Änderung ausführen. Anschließend State-/Gesamttests, Vet, Format und Race prüfen.
- Wiederanlauf: bestehende Epochen- und Recoverybarrieren bleiben unverändert. Die Prüfung erteilt keine Start-, Backend- oder Commitfreigabe und ersetzt keine Betriebsgates oder tatsächlichen Restoretests.
- Lokaler Nachweis (Linux/amd64, Go 1.27.4): Regression vor Änderung für alle drei ungültigen Claims fehlgeschlagen, danach einschließlich Auditprüfung bestanden. `go test -count=1 ./...`, `go vet ./...`, Formatprüfung und `go test -race -count=1 ./internal/state` bestanden. Keine CI-, Hosttrennungs- oder Produktfreigabe aus diesem Teilnachweis.

### Fortsetzung: Claimgültigkeit bis zum Auditabschluss

- Problem: Die lokale Secretübergabe prüft den Claim vor dem Lesen und Entschlüsseln; die Lease kann während dieser Arbeit ablaufen. Der gemeinsame Owner muss deshalb nach dem Operationscallback und vor dem Auditcommit erneut Claim, Epoche und vollständige Locks prüfen. Bestehende Scope-/Dispatch-/Agentenprüfungen und der Auditcommit bleiben unverändert.
- Auch bei Agentenjobaufrufen bindet der Owner den zertifikatsauthentifizierten Agenten an die erwartete Identität und prüft ihn nach dem Callback erneut. Die operationseigenen Scope- und Dispatchprüfungen bleiben verpflichtend.
- Tests: echte SQLite-Transaktionen mit synthetischen Claims und Zertifikaten prüfen Ablauf während des Callbacks, verlorene Sperre, falsche Agentenbindung, Widerruf, Rollback, Ablehnungsaudit und gültigen Erfolg. Bestehende Secret-/Agent-/Recovery-/Nebenläufigkeitsfälle bleiben erforderlich. Keine Host-, Netzwerk- oder Formatänderung; die abgeschlossene Transaktion bleibt der dokumentierte Annahmepunkt.
- Grenzen: Ein nach dem Auditcommit übergebenes Secret ist nicht zurückrufbar. Kein Unlock, keine Änderung von Claims oder Backupdaten und keine Abnahme der offenen AP03-Betriebsgates.
- Lokaler Integrationsnachweis auf Linux/amd64 mit synthetischen Daten: `TestNativeAgentGrantVaultDispatchRecipientAndPasswordPipe`, `TestNativeAgentRunTiesWatchGrantLauncherAndServerCompletion` und `TestNativeSourceOwnerRunnerReceiptCommitRestoreAndRestart` bestanden. Verwendet wurden der gepinnte restic-0.19.1-Build (`0196ad084c189da99b47cc6dfab3a738d5196949864034851faa86d0b233800e`), ein lokal gebauter und per SHA-256 gebundener Launcher sowie ein neuer privater temporärer Laborparent. Der letzte Test prüfte den isolierten Restore von 264 Manifest-Einträgen nach Runner-Neustart. Diese Ergebnisse sind kein Nachweis für die separate Labor-VM oder eine Betriebsfreigabe.
- Lokale Prüfungen: Regressionen für Leaseablauf/Lockverlust und Agentenbindung/-widerruf jeweils zuerst fehlgeschlagen und nach der Korrektur bestanden; `go test -count=1 ./...`, `go vet ./...`, `gofmt`, `git diff --check`, Race für State/Restic/Server und Cross-Builds für Windows/amd64 und macOS/arm64 bestanden. Cross-Builds sind keine nativen Plattformtests. Serverseitige CI steht getrennt aus.

### Fortsetzung: verwaltete Benutzeridentität beim Abschluss

Auch nicht jobgebundene verwaltete Benutzer können während einer längeren transaktionalen Vault-, Restore- oder Retentionoperation ihre Zertifikatsgültigkeit verlieren. Der gemeinsame Owner prüft vor der Entscheidung daher dieselbe verwaltete Identität mit Rolle und vollständigen Scopes erneut; statische Bootstrap- und lokale CLI-Bindungen behalten ihre vorhandene Vertrauensgrenze. Ein Widerspruch rollt den Operations-Savepoint zurück und führt zum bestehenden bereinigten Ablehnungsaudit. Tests verwenden synthetische temporäre Identitäten und prüfen gültigen Erfolg, Widerruf, Rollen- und Scopeänderung sowie Rollback. REQ-UI-002, REQ-OPS-003; SEC-004/005/008/019. Keine Schema-/Netzwerkänderung, keine Freigabe oder Behauptung über rückwirkenden Widerruf bereits übergebener Daten.

Die Objektbereiche der ursprünglichen Identität werden defensiv kopiert, bevor der Callback sie sieht; eine gleichzeitige Manipulation von Callbackwert und gespeicherter Bereichsbindung darf die Abschlussprüfung nicht täuschen. Jobaufrufe verweigern ausdrücklich die Kombination mit lokaler CLI- oder Bootstrap-Autorität. Beide Fälle sind durch zuerst fehlgeschlagene Regressionen abgedeckt. Lokale Go-Gesamttests, Vet, Formatprüfung, Race für State/Server und Windows-/macOS-Cross-Builds bestanden; dieselben drei oben beschriebenen nativen Agenten-/Restoreproben wurden mit der endgültigen Implementierung erneut erfolgreich ausgeführt. Serverseitige CI und unabhängiger Sicherheitsreview bleiben getrennte Nachweise.

Nachweisergänzung: Abbruch vor und während des gemeinsamen transaktionalen Callbacks sowie ein synthetisch scheiternder Auditinsert hinterlassen weder Teiländerungen noch eine erfolgreiche Freigabe; bei vorhandenem Auditfehler bzw. bereits abgebrochenem Kontext wird auch der tatsächliche `UseJobSecret`-Consumer nicht aufgerufen. Der Claim und seine Locks bleiben geschützt. Die Tests verwenden ausschließlich temporäre SQLite-Datenbanken und einen synthetischen Secretmarker; SEC-008/019/020/021, REQ-OPS-003. Ein abgebrochener Kontext kann ein Ablehnungsaudit verhindern; in diesem Fall rollt die gesamte Transaktion zurück, statt einen erfolgreichen Audit- oder Freigabestatus zu behaupten. `go test -count=1 ./...`, `go vet ./...` und der gezielte Race-Test bestanden lokal auf Linux/amd64 mit Go 1.27.4.

## Fünfter Abschnitt: externe Auditsicherung und Recoveryadministration

[Sicherheitsentscheidung und Arbeitsvertrag](../../architecture/2026-10-27-audit-witness.md). Zusammenhängend implementieren: Schema 5, vorbereitete idempotente Publikation, unabhängiger nativer mTLS-Auditdienst, bestätigte Rotation mit Sequenzanker, begrenzter Serverworker, frische extern gebundene Recoveryadministration. Alte Identitäten vollständig widerrufen; ausschließlich neuer lesender Administrator, weiterhin gesperrte Backendjobs/Secrets. Native Negativ-/Verbindungsverlust-/Prozessverlust-/Wiederanlauf-/Recoverytests und CI vor Teilabnahme. Keine allgemeine Produkt-/Backendfreigabe.

- [x] Schema 5, geprüfte Migration und Prozessverlust; ältere Schema-4-Recoveryarchive nur im neuen isolierten Ziel anheben.
- [x] Eigener nativer unabhängiger Auditdienst, mTLS-Rollen und dauerhaft idempotente Annahme; echte Autorisierungsidentität in externen Datensätzen/Freigaben.
- [x] Dauerhaftes Pending, Abgleich mit Originalereignissen, bestätigte Präfixrotation, erhaltene Sequenzanker und begrenzte Chargen auch bei beiden vollen langen Ledgern.
- [x] Gebundene Witnesskonfiguration und Startabgleich, sichtbarer lokaler/bestätigter Fortschritt, begrenzter Hintergrundworker; alter leerer Puffer wird nicht als aktuell akzeptiert.
- [x] Neue CSR, unabhängige Recoveryautorität, andere Writeridentität und frische Bestätigung; sämtliche alten verwalteten Identitäten widerrufen. Nur neuer lesender Administrator, weiterhin gesperrte Jobs/Secrets; spätere Epochenänderung sperrt bestehende Verbindungen bei weiteren Requests.
- [x] [Code e5fd603](https://github.com/Skrockle/Ur-BackupOS/commit/e5fd60372ee1f87b43845744af67f948462a43ec), [alle acht CI-Jobs bestanden](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40597470033). Beide nativen Builds mit identischem Commit und `modified=false`; [Bedienung, Nachweise und Grenzen](../../development/2026-10-27-audit-witness.md).
- [ ] Aussteller-/PKI-Audit und öffentliche Browseradministration. Infrastrukturzertifikatsbetrieb/-rotation, tatsächliche unabhängige Host-/Dateirechte-/LUKS-Trennung, Quoten-/Historienbetrieb und unabhängige Sicherheitsabnahme bleiben vor Produktbetrieb offen. Reale Backendfencing-/Abgleich-/Recoveryfreigabe bleibt #14/#17/AP20.

Nächster AP03-Abschnitt: Aussteller-/PKI-Audit an die gemeinsame sichere Auditsicherung anbinden und danach die vorbereitete Sitzungs-/CSRF-Verwaltung in die Browseradministration integrieren. Kein Paketabschluss oder Produktfreigabe aus dem begrenzten Administrations-Recoveryweg.

## Vierter Abschnitt: Vault, Jobübergabe und isoliertes Recovery

[Arbeitsvertrag und Sicherheitsentscheidung](../../architecture/2026-10-27-vault.md). Zusammenhängend umsetzen: Schema 4 mit geprüfter Migration, versionierte verschlüsselte Secrets, Rollen-/Scopeprüfung und Audit, aktuelle Jobclaims als Freigabegrenze, native CLI ohne Klartextausgabe, unabhängiger age/tar-Export und Wiederherstellung mit dauerhaftem Sicherheitsgate. Danach passende Gesamttests, native CI, Commit und GitHub-Nachweise. Keine zusätzliche Methodenfreigabe zwischen diesen Schritten; AP03 bleibt bis zur vollständigen Paketabnahme offen.

- [x] Schema 4 einschließlich geprüfter nativer Migration 1/2/3→4; Widerrufe/Jobs/Locks und Prozessverlust geprüft.
- [x] Versionierter age-Vault, erwartete Vorgängerversion, Rollen-/Objektgrenzen, bereinigtes Audit, Quoten und atomare Hauptschlüsselrotation einschließlich Rollback.
- [x] Aktuelle echte Claims/Locks vor synchroner Secretübergabe, native Pipe-Prozessprobe, CLI ohne Klartextausgabe und lesende mTLS-Metadaten-/Auditendpunkte mit direkten Rollen-/Scope-/Headernegativen.
- [x] Unabhängiger age/USTAR-Export, Prüfung sämtlicher Wertversionen und isoliertes Recovery bei fehlendem Original; bleibende Sperre vor Serverstart/Jobclaims/Secretfreigabe. Negative Archive und vollständiger tar-Abschluss geprüft.
- [x] [Code 198cf32](https://github.com/Skrockle/Ur-BackupOS/commit/198cf32511667bffe50d0e1a98fd39bce79204e8), [alle acht CI-Jobs bestanden](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40551527850), nativer Build mit `modified=false`. [Bedienung und Grenzen](../../development/2026-10-27-vault.md).
- [ ] Geschützte externe Auditrotation/-ankopplung, aktueller externer Widerrufs-/Recoverykontext und kontrollierte Recoveryfreigabe; Aussteller-/PKI-Audit und öffentliche Browseradministration. LUKS-/Swap-/Medien-/Ersatzhost-/Sicherheitsabnahme bleiben Freigabegates.

Der in AGENTS.md festgehaltene Arbeitsmodus schließt größere zusammenhängende Abschnitte einschließlich Commit/CI/Nachweisen ab, ohne nach jedem Teilschritt ein erneutes „Weiter“ anzufordern. Der fünfte Abschnitt ergänzt den externen Audit-/Administrations-Recoveryvertrag. Reale native Backup-/Restoreadapter folgen gemäß den GitHub-Abhängigkeiten in #14/#17; kein Paketabschluss aus dem Vault-Teilstand.

## Dritter Abschnitt: Offline-PKI und verschlüsselte Schlüsseldateien

[Sicherheitsentscheidung und Arbeitsvertrag](../../architecture/2026-10-27-offline-pki.md). Gemeinsame Go-Pakete `privatefs`, `secrets`, `pki`; bestehende POSIX-Schutzregeln und Clientzertifikatsprofile werden geteilt. Standard-age-Dateien und PKCS#8/PKCS#10/X.509; keine Online-CA und kein Datenbankschemawechsel. Neue lokale CLI-Kommandos erzeugen ausschließlich neue private Bundles. Falsche Schlüssel, Manipulation, Abbruch, Dateilinks, unvollständige Bundles und CSR-Eskalation zuerst RED prüfen, danach echte Aufnahme über die vorhandene mTLS-/SQLite-Grenze. Go-Gesamttests, Vet und native CI nachweisen. Vollständiger Vault, externe Audit-/Recoveryqualifikation und Browseradministration bleiben eigene offene Schritte.

- [x] Offline-Ausstellung, verschlüsselte Standarddateien, gemeinsame Schutz-/Profilregeln und CLI implementiert.
- [x] Eigene Zertifikate über echte mTLS-/SQLite-Aufnahme, Rotation und Widerruf geprüft; Parserregression RED→GREEN, Negativ-/Flush-/Wiederanlauf-/Nebenläufigkeitsfälle bestanden.
- [x] [Finaler Code e363d10](https://github.com/Skrockle/Ur-BackupOS/commit/e363d104b51b144009cbf13983de20d0d903ebd7), [alle acht CI-Jobs bestanden](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40541831518), nativer Build mit `modified=false`. [Bedienung und vollständige Grenzen](../../development/2026-10-27-offline-pki.md).

Der vierte Abschnitt ergänzt inzwischen den nativen Vault, die Jobübergabe und einen isolierten Recoveryexport. Externe Audit-/Widerrufssicherung, kontrollierte Recoveryfreigabe, Aussteller-Audit und Browseradministration bleiben offen. Keine Paket- oder Produktfreigabe aus dem Offline-PKI-Teilstand.

[Sicherheitsentscheidung](../../architecture/2026-10-27-access-control.md), [Issue #13](https://github.com/Skrockle/Ur-BackupOS/issues/13). Gemeinsame Go-Codebasis, vorhandene mTLS-Serverbasis und SQLite/Jobsteuerung. Keine realen Nutzdaten, Schlüssel oder Geräte für Tests. SEC-004–008/019/022; REQ-CLIENT-001, REQ-UI-002, REQ-OPS-003.

- [x] Gemeinsame Rollen-/Objektentscheidung und begrenzte private Bindungen implementieren; alle Ressourcen eines Archivjobs prüfen. Lesenden Jobstatus an echte mTLS-/SQLite-API anbinden. Bestehende Status-/Scrapergrenzen erhalten.
- [x] Internen Browser-Sitzungs-/CSRF-Vertrag mit direkter Request-Negativmatrix und begrenzten Ressourcen implementieren; bis zum Audit-/Lifecycleanschluss keine Schreibendpunkte freigeben. Noch kein öffentlicher Login-/Logoutendpunkt.
- [x] Persistente Enrollment-/Identitäts-/Rotation-/Entzugsverwaltung mit ausdrücklicher geprüfter Migration konkretisieren und implementieren. Abbruch und bestehende TLS-Verbindungen prüfen. Eigene lokale CA-/CSR-Ausstellung im dritten Abschnitt ergänzt.
- [ ] Geschützte Secretübergabe und bereinigtes geschütztes Audit inklusive Marker-/Export-/Recoverytests umsetzen; Verschlüsselungsfreigabe an tatsächlich qualifizierten Dienstebereich binden.
- [ ] Gesamttests, Vet, Race/CI, Dokumentation und Issueabnahme. #13 bleibt bis zum vollständigen Nachweis offen.

Stufe 1 hat keine neue Datenbankversion und führt keine Backendoperation aus. Statische Fingerprintkonfiguration ist kein dynamischer Identitätsdienst. Rückfall lehnt neue Konfigurationsfelder/Rollen ab, statt sie auf unsichere Vorgaben umzudeuten. Tests müssen echte vorhandene Policys auflösen, anstatt die behaupteten Ressourcen des Aufrufers zu prüfen.

## Ausführungsnachweise und Grenzen

Begonnen nach Abnahme AP02: `fae85af`, CI 40474422393 vollständig erfolgreich. Der erste AP03-Teilstand umfasst gemeinsame Rollen-/Objektprüfung und den internen Sitzungsvertrag; #13 insgesamt bleibt offen.

Rollen-/Objektmatrix und neue APIs zuerst RED → GREEN. Echte mTLS-Anfragen an temporäre SQLite-Jobs prüfen fremde Quellen/Repositories, beide Archivziele, wirkungslose Rollenheader und unveränderte Status-/Scrapergrenzen. Bindungsslices werden kopiert; doppelte Identitäts-IDs werden beim Start abgewiesen (funktionaler Regressionstest RED → GREEN).

Sitzungs-/CSRF-Requesttests verwenden synthetischen verifizierten TLS-Zustand: Fristen, Cookieattribute, Zertifikatsbindung, Logout, Herkunft, doppelte Header/Cookies, 128/4-Quoten und parallele Erzeugung. Zusätzlich funktionale Regressionen RED → GREEN für unabhängige absolute Frist, überholende Requests und die Uhrzeitaufnahme eines blockierten Logins. Öffentliche Methoden erfassen selbst `time.Now` innerhalb der Sitzungssperre; Zeitwert-Testhilfen bleiben paketprivat. 32 parallele öffentliche Requests geprüft. Keine Hostuhr verändert und kein physischer Standby-/Resume-Nachweis behauptet.

Lokal Go 1.27.3/Linux amd64: vollständige Suite `go test -count=1 ./...`, `go vet ./...`, `gofmt` und `git diff --check` bestanden. [Bedienung und verbleibende Grenzen](../../development/2026-10-27-access-control.md).

Code der ersten Stufe: [590d9d2](https://github.com/Skrockle/Ur-BackupOS/commit/590d9d2a6c171f6e8a020826da2eb2fd3223a3ab), [CI 40491060368](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40491060368). Alle acht Jobs sind erfolgreich: Unit-Tests/Vet auf Linux/Windows/macOS, Race auf Linux/macOS, Format/Fuzz, Advisoryscan, Cross-Builds, Gate und bestehender Entwicklungspublisher. Windows-Stateintegration bleibt übersprungen und unqualifiziert. Der lokale Serverbuild meldet exakt diesen Commit mit `modified=false`.

Persistentes Enrollment, Rotation und Entzug auf bestehenden TLS-Verbindungen, geschützte Secrets, bereinigtes Audit und die öffentliche Browseranbindung sind weiter offen. Dieser erste Teilstand hatte noch keine Identitäts-Schreibpfade und war nicht backupbereit. Der zweite Abschnitt unten erweitert dies ausdrücklich um native Identitätsoperationen. Frühere Teil- und Friststände haben ihre jeweiligen nativen CI-Prüfungen bestanden; maßgeblich für den finalen Code ist der oben verlinkte Lauf.

## Zweiter Abschnitt: Schema 3 und verwaltete Zertifikatsbindungen

[Sicherheitsentscheidung](../../architecture/2026-10-27-persistent-identities.md), [Bedienung, Nachweise und offene Grenzen](../../development/2026-10-27-managed-identities.md). Gemeinsamer Store/Accessvertrag mit FK-gebundenen Bereichen, gehashten einmaligen Einladungen und begrenztem Audit. Native Aufnahme, zweistufige Zertifikatsrotation und administrativer Widerruf sind im ausdrücklichen optionalen Verwaltungsmodus angebunden. Keine privaten Zertifikatsschlüssel oder Rollenbehauptungen in Protokollanfragen. Keine Browser-Schreibfreigabe.

Lokale Gesamttests und Vet bestanden; neue APIs zunächst RED → GREEN. Echte mTLS-Verbindungen wiederverwendet und nach Rotation/Widerruf erneut geprüft. Parallelität/Replay/Expiry, volle Auditbereiche, Transaktionsabbruch, bereinigte CLI-Tokenausgabe, Migration 1/2→3 mit unabhängiger Vorherkopie, erhaltenen Jobs/Locks und abruptem Migrationsprozess geprüft. Der native CI-Nachweis ist unten dokumentiert.

Dieser zweite Abschnitt verwendete bereits ausgestellte Zertifikate als ausdrücklich begrenzte Zwischenstufe. Der dritte Abschnitt ergänzt lokale CA-/CSR-Ausstellung und verschlüsselte Schlüsseldateien. #13 bleibt für vollständigen Vault/Secretübergabe, Aussteller-/Schlüssel-Audit, externe Widerrufs-/Audit-/Recoveryqualifikation und öffentliche Browserintegration offen.

[Implementierung 30a9f55](https://github.com/Skrockle/Ur-BackupOS/commit/30a9f55e0b711ba6655d221b146582ddf98b220a), [CI 40526562199](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40526562199): alle acht Jobs erfolgreich, einschließlich Unit-Tests/Vet auf Linux/Windows/macOS, Race auf Linux/macOS, Format/Fuzz, Advisoryscan, Cross-Builds, Gate und bestehendem Entwicklungspublisher. Windows-Stateintegration bleibt übersprungen/unqualifiziert. Der native Serverbuild meldet diesen Commit mit `modified=false`. Der Publisher verteilt weiterhin nur Checker/Updater.
