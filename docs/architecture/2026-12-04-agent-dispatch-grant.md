# AP05: Secret-Zustellung an den Agenten über den Dispatch-Owner

## Kontext und Status

- 4. Dezember 2026, Projektentwicklung (Claude, Auftrag Justus); **vorläufig entschieden**. [AP05/#52](https://github.com/Skrockle/Ur-BackupOS/issues/52); REQ-CLIENT-001/002, REQ-ARCH-002; SEC-003/006/008/011/016/017/018/019/020.
- Betroffene Komponenten: `internal/server` (Dispatch-Owner, neue Route `POST /api/v1/agent/grant`), `internal/agentwire` (Grant-Anfrage und -Antwort), `internal/agentclient` (`Client.Grant`), `cmd/urbackupos-agent` (Grant vom Controller statt vorab abgelegter Datei). Kein Schemawechsel, keine Änderung an `state.SealAgentJobSecret`.
- Problem: Der [Dispatch-Owner](2026-12-03-agent-dispatch-owner.md) claimt und bindet Agentenjobs, aber der Produktionsserver stellt dem Agenten kein Repositorysecret zu. `SealAgentJobSecret` hat keinen Produktionsaufrufer; der Agent liest das Envelope bisher aus einer im Labor vorab abgelegten Datei (`grant_file`). Unter dem echten Dispatch-Owner kann daher kein Backup laufen ([Prozessnachweis](../development/2026-12-03-agent-dispatch-native.md), Abschnitt „Offen“).
- Bisherige Entscheidung: Die [gebundene Agentenschlüsselübergabe](2026-10-30-agent-secret-grants.md) legt Inhalt, Empfänger und Transaktion fest und schließt einen „öffentlichen Grantendpunkt vor vollständiger gemeinsamer Start-/Pool-/Helperadmission“ aus. Diese Entscheidung präzisiert, unter welcher Admission der Endpunkt zulässig ist; Inhalt, Empfängerbindung und Vaulttransaktion bleiben unverändert.

## Optionen und Entscheidung

1. **Status quo** (Envelope nur als vorab abgelegte Datei) — verworfen: kein Betriebspfad; jede Ausführung bräuchte einen manuellen Schritt pro Execution, und die Datei läge länger als nötig auf dem Client.
2. **Secret im Offer mitliefern** — verworfen: Offers werden wiederholt abgefragt und beobachtet; jeder Poll würde eine Freigabe auslösen oder zwischenspeichern, und das Offer ist ausdrücklich kein Secretträger.
3. **Allgemeiner Secretendpunkt mit Vaultreferenz oder Empfänger aus der Anfrage** — verworfen: widerspricht der bestehenden Regel, dass Empfänger und Vaultreferenz nie aus Netzwerkdaten stammen.
4. **Grant ausschließlich für Executions, die der Dispatch-Owner gerade hält (gewählt).** Der Agent nennt nur Job-ID und Execution-ID eines ihm angebotenen Laufs. Der Server sucht den Lauf im Arbeitsspeicher des Dispatch-Owners; nur ein dort geführter, gebundener und noch erneuerter Claim kann eine Freigabe auslösen. Policy, Empfänger, Secret-ID und -Version stammen aus der privaten Registrierung, Claim/Token/Epoche aus dem gehaltenen Datensatz.

Admission: Der Claim entsteht ausschließlich über `ClaimNextObservedScoped` mit Pool-, Startfrist-, Lock-, Worker- und Recoverybarriere und wird per `BindAgentDispatch` an die aktive Identität gebunden. Damit ist die serverseitige Start-/Pooladmission vor jeder Freigabe erfüllt. Die Helper-/Quelladmission bleibt beim Agenten (gepinnter Launcher, Quellprofil, Startfrist auf Kernelzeit) und wird durch das Envelope nicht ersetzt.

Datenfluss:

- `POST /api/v1/agent/grant`, nur mit verwaltetem mTLS, Rolle `agent`, gemeinsamer strenger Nichtbrowser-JSON-Transport. Body `{"protocol_version":1,"job_id":…,"execution_id":…}`, unbekannte oder doppelte Felder abgelehnt.
- Ohne Dispatch-Owner oder ohne `agent_dispatch.vault_identity` antwortet die Route 404; jede andere Ablehnung einheitlich 403 ohne Hinweis auf Job- oder Registrierungszustand.
- Der Owner prüft unter seiner Sperre: Execution wird gehalten, Job-ID passt, Registrierung für die Policy vorhanden, noch keine Zustellung. Dann ruft er `SealAgentJobSecret` mit dem gehaltenen Claim, dem Fingerprint der aktuellen TLS-Verbindung, der Registrierung und der Vaultidentität auf. Diese Transaktion prüft erneut Identität, Rechte, Claim (Token, Epoche, Lease, Locks, Startfrist), Dispatchzeile, nicht terminale Beobachtung, Policy/Source/Repository, Secret-Purpose und -Version und schreibt `secret.released` vor der Ausgabe.
- Antwort `{"format":1,"envelope":…}` mit `Cache-Control: no-store`, höchstens 32 KiB. Der Agent öffnet es nur mit `agentgrant.Open` gegen das erwartete Offer und seine lokale native Repository-ID und Configdigest.
- Höchstens eine Zustellung pro Execution. Ein abgelehnter Vaultaufruf (etwa fremder Fingerprint) verbraucht sie nicht; eine erfolgreiche zählt auch, wenn die Antwort verloren geht. Endet die Erneuerung (Claimverlust, Laufgrenze, Dienstende), verschwindet der Datensatz und jede weitere Anfrage wird abgelehnt.
- Agent: Ist `grant_file` leer, fordert `urbackupos-agent` das Envelope über dieselbe mTLS-Verbindung an (10 s Frist). Ist `grant_file` gesetzt, bleibt der bisherige Laborweg unverändert.

Bewertung: Sicherheit wie unten; Restaurierbarkeit unverändert; Wartung gering (ein Handler, ein Clientaufruf, keine neue Storelogik); Leistung eine zusätzliche Anfrage pro Execution; keine Kosten.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Repositorypasswort (restic) der gebundenen Quelle, Vaultschlüssel des Controllers, Claim-Token/Epoche, Auditkette, Execution-Identität.
2. **Vertrauensgrenzen:** Der Agent ist unvertrauenswürdig bis auf seine authentifizierte Identität. Er liefert nur zwei IDs. Der Controller entscheidet allein anhand seines gehaltenen Claims, der privaten Registrierung und des Stores. Das Envelope ist mit age an den registrierten Empfänger verschlüsselt und läuft zusätzlich über die authentifizierte Server-TLS-Verbindung; age allein authentifiziert den Absender nicht.
3. **Angreifer/Fehler:** Ein fremder Agent kennt die Execution-ID nicht (nur dem gebundenen Agenten angeboten); selbst mit ihr scheitert die Vaultprüfung an Identität und Bindung, ohne die Zustellung zu verbrauchen. Ein kompromittierter gebundener Agent erhält genau das Secret, das er für seinen Lauf ohnehin braucht, einmal. Wiederholte Anfragen erzeugen keine weiteren Freigaben und füllen das Audit nicht. Serverneustart: Der Claim wird `reconciling`, nie neu gebunden, also keine Freigabe. Widerruf, abgelaufenes Zertifikat, Recovery-Modus, voller Audit, terminale Beobachtung oder Claimverlust sperren über die bestehende Transaktion. Nicht betroffen: Restore-, Katalog-, Prune- und lokale Jobpfade (kein Zugriff auf diese Route).
4. **Rechte und Secrets:** Der Controller liest die Vaultidentität nur im Grant-Aufruf; sie muss außerhalb des Registrierungsbundles, des State-Verzeichnisses, der TLS-/Witness-Dateien und aller lokalen Workerwurzeln liegen und wird beim Profilstart als gültige age-Identität geprüft. Kein Klartext in HTTP, Logs oder Dateien; Puffer werden nach Gebrauch gelöscht. Keine Archiv-, S3- oder Vaultmasterschlüssel.
5. **Datenerhalt:** Kein Schreiben außer dem bestehenden atomaren Vaultaudit. Kein Commit, kein Unlock, keine Änderung an Execution, Attempt oder Locks. Die Safe-Retry-Evidenz des Dispatch-Owners (nie freigegebenes Secret) bleibt gültig: Nach einer Zustellung ist für diesen Job kein Safe-Retry mehr möglich, auch wenn die Antwort verloren ging (fail-closed).
6. **Wiederherstellung:** Unberührt. Restore läuft weiter über den Produkt-Restorepfad des Controllers; das Envelope ist kein Restoreschlüssel für Dritte.
7. **Gegenmaßnahmen und Alternativen:** Nur gehaltene Claims, nur zwei IDs als Eingabe, einmalige Zustellung, einheitliche Ablehnung, bestehende Vaulttransaktion als einziger Freigabepfad, Profilprüfung der Schlüsselablage vor State-Übernahme. Verworfen: Secret im Offer, Empfänger aus der Anfrage, mehrfache Zustellung pro Execution (Auditflutung, unklare Safe-Retry-Evidenz).
8. **Restrisiken:** (a) Ein einmal zugestelltes Passwort kann der Agent behalten; TTL ist keine kryptografische Rücknahme (bestehende Grenze, siehe Schlüsselübergabe). (b) Geht die Antwort verloren, scheitert der Lauf und bleibt bis zur Laufgrenze gefencet; ein Safe-Retry ist danach ausgeschlossen. (c) Der Completion-Owner bleibt quarantiniert, und ein Commit setzt weiterhin eine gehaltene Lease derselben Controllerepoche voraus. Ein vollständiger Backupabschluss unter dem Dispatch-Owner ist damit noch nicht möglich. (d) Kein VM-Nachweis. Keine Produktfreigabe.

## Nachweis und Freigabe

- Tests (Linux-Sandbox, Go 1.27.0):
  - `TestAgentDispatchGrantDeliversOnceToTheBoundAgent`: fremde Execution, fremder Job und fremder Fingerprint abgelehnt, ohne die Zustellung zu verbrauchen; gebundener Agent öffnet das Envelope mit `agentgrant.Open` und erhält genau das Repositorypasswort; Klartext nicht im Envelope; zweite Anfrage abgelehnt; Execution bleibt `running`.
  - RED-Kontrolle: Wird die Zustellung nach Erfolg nicht als verbraucht markiert, scheitert der Test an „grant delivered a second release for the same execution“.
  - `TestAgentDispatchGrantRefusedWithoutVaultIdentityOrAfterClose`, `TestAgentDispatchGrantProfileProtectsTheVaultIdentity` (relativ, fehlend, im Registrierungsbundle, im State-Verzeichnis, keine Identität), `TestAgentGrantRouteDeliversBoundedEnvelope` (200, JSON, `no-store`, Agentendecoder, Wiederholung 403, ohne Owner 404).
  - `TestManagedEnrollmentRotationAndLiveConnectionRevocation` (echter mTLS-Server, beide PKI-Varianten): Route ohne Dispatch-Owner 404, Administrator 403, GET 405, ungültige Execution-ID, Zusatzfeld `recipient` und Browser-Origin 400.
  - `internal/agentwire`: Anfrage enthält nur Version und zwei IDs; Antwort begrenzt. `internal/agentclient`: Grant über echtes mTLS, fremdes Offer erreicht das Netz nicht. `cmd/urbackupos-agent`: Konfiguration ohne `grant_file` wird angenommen.
- Noch offen: nativer Ende-zu-Ende-Lauf unter dem Dispatch-Owner (Grant, Backup, Agententod) auf der Labor-VM; Commit unter dem Dispatch-Owner (Lease derselben Epoche) und Aufhebung der Completion-Quarantäne; Registrierungswechsel und Rotation über den auditierten Konfigurationsowner.
- Migration/Rückfall: Kein Schemawechsel. Ohne `vault_identity` im Profil verhält sich der Server wie bisher. Der Agent kann über `grant_file` beim Laborweg bleiben.
