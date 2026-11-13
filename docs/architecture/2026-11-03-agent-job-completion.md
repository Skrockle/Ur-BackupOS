# Unabhängiger nativer Jobabschluss für Agentenläufe

## Kontext und Status

- AP03/#13 mit AP04/#14, AP05/#15 und AP08/#17; 3. November 2026. Verantwortlicher: Agentenleitstand im Auftrag des Paketverantwortlichen. Status: vorläufig entschieden, Projektentwicklung. Interner Baustein, kein öffentlicher Endpunkt, keine Produktfreigabe.
- Problem: Nach einem Agentenlauf bleibt der serverseitige Backupjob dauerhaft im Zustand `running`/`reconciling`. Es existiert kein serverseitiger Pfad, der die Abschlussbelege eines Agentenlaufs gegen das server-eigene native Repository prüft und den Job atomar auflöst. Der Labornachweis `internal/nativelab/agent_grant_test.go` behauptet ausdrücklich „kein erfundener Jobcommit“; der Controllerclaim bleibt laufend/geschützt.
- Auslöser: AGENTS.md-Hinweis „Durchgängiger Agentenlauf und unabhängiger nativer Jobabschluss bleiben offen“. Betroffene REQ-CLIENT-001/002, REQ-JOB-001; SEC-003/006/008/011/012/016/019/020/021.
- Bisherige Entscheidungen: [Erneuerbare Claims und Abschlussbelege](2026-10-29-native-job-execution.md) fordern „Ein geschützter dauerhafter Ausführungsbeleg und eigenständig erneut gelesenes natives Inventar müssen den Erfolg bestätigen; fehlende/ungeklärte Belege blockieren statt zu wiederholen“. [Gebundene Agentenschlüsselübergabe](2026-10-30-agent-secret-grants.md) fixiert den Secret-/Dispatchfluss. Der [interne Serveranschluss](../development/2026-10-30-managed-native-server.md) trennt Transportupload vom Jobcommit. Präzisierung: der Commitpfad für Agentenläufe war damit noch nicht festgelegt.

## Optionen und Entscheidung

1. Status quo (Job verbleibt `running`/`reconciling`) — verworfen: Jobs terminieren nie; Leases, Epochenausführungen und Workerbindungen bleiben dauerhaft gebunden; Reconciliation dreht endlos als Unknown.
2. Abschluss über den Agentenstatus (`POST /api/v1/agent/status` um eine Erfolgsmeldung erweitern) — verworfen: „Kein Import von Agenten-JSON als state.Outcome“; `DecodeStatus` hat ausdrücklich keine Erfolgsphase, Statusmeldungen sind unvertrauenswürdige Beobachtungen, und ein angeblicher Commit wird mit 403 abgewiesen.
3. Serverseitiger unabhängiger Abschlussowner (gewählt): Der Server besitzt das native Repository (restreceiver). Er prüft den Backup-Snapshot eigenständig schreibgeschützt über den gepinnten Engine-Lesepfad — genau ein Snapshot mit passender Ausführungsidentität (ID, Tags instance/policy/job/execution, Hostname/Pfad), roher Index-Digest, native Locks abwesend — und löst den Job ausschließlich über den bestehenden `Store.Resolve` mit `Outcome{Status: Committed, Reference: …, Quiescent: true}` auf. Transportupload (Agent) bleibt getrennt vom Jobcommit (Server).

Datenfluss und Schnittstellen:

- Der verwaltete interne Abschlussdienst ist ein ausdrücklich konfiguriertes Opt-in wie `newLocalJobs` (privates Profil, kein automatischer Start, kein öffentlicher Endpunkt). Er enumeriert in begrenzten Durchläufen mit monotonen Fristen die laufenden bzw. `reconciling` Agenten-Dispatches.
- Pro Ausführung: frische Transaktionsprüfung des Claims über den bestehenden `checkedClaim`-Pfad (Token/Epoche/Lease/Admission/Locks), Dispatch-Bindung (Identity/Epoche/Job/Policy/Kind=backup) und letzte Beobachtung nicht `failed`/`awaiting_reconciliation`.
- Unabhängige native Prüfung des server-eigenen Repositories: schreibgeschützt, ohne das lokale Laufzeitjournal oder ein lokales Quellprofil zu verlangen. Genau eine passende Snapshot-Identität, roher Snapshot-/Index-Digest, native Locks abwesend. Das Repositorypasswort fließt ausschließlich über den gemeinsamen Vaultconsumer (`UseJobSecret`) im bestehenden Scope; keine neue allgemeine Secretlese-API.
- Erfolg ausschließlich über `Store.Resolve`. Fehlende, mehrdeutige oder widersprüchliche Belege blockieren (Verbleib im `reconciling`/Unknown) und fencen; niemals Wiederholungsflag, Löschung oder erfundener Beleg. Fremde/native Vorgänge außerhalb der gebundenen Ausführung werden nie adoptiert.
- Keine Schemaänderung; vorhandene Job-, Lock-, Dispatch- und Belegformate bleiben bestehen. `sourceexec`-Prozessbelege bleiben getrennte, nicht autoritative Supervisorfakten.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Job- und Punktzustand, native Snapshots, Ressourcenlocks, Repository-/Secretidentität, unabhängige Abschlussbelege.
2. Vertrauensgrenzen: Der Agent meldet ausschließlich unvertrauenswürdige Beobachtungen ohne Autorität. Der Server prüft schreibgeschützt sein eigenes Repository und ist alleiniger Commitowner über `Store.Resolve`. Browser und Agent erhalten keinen Abschlussendpunkt; das Fremdbackend ist nicht betroffen.
3. Angreifer/Fehler: Ein kompromittierter Agent kann keinen Erfolg behaupten (keine Erfolgsphase, kein Outcome-Import). Gefälschte Dispatch-/Claim-Epochen scheitern an der Transaktionsprüfung. Abbruch, Verbindungsverlust oder Controllerneustart halten Locks, Claim und Belege; fehlendes Snapshot verbleibt im `reconciling`, ohne gelöscht oder wiederholt zu werden. Fremde Snapshots (andere Jobs, andere Ausführungen) werden durch genaue Tag-/ID-Bindung nie adoptiert.
4. Rechte und Secrets: minimal — Vaultpasswort des eigenen Repositorys über `UseJobSecret` im bestehenden Scope; keine neuen Secretlese-APIs; keine Secrets in Argumenten, URLs, Logs oder Ausgaben; bereinigte typisierte Fehler.
5. Datenerhalt: Die Commitgrenze bleibt ausschließlich `Store.Resolve`. Die Referenz bindet die tatsächlich geprüfte Snapshot-Identität. Native Locks werden nie automatisch entfernt; Exitcodes oder Snapshots allein begründen keinen Erfolg.
6. Wiederherstellung: unberührt — vorhandene gesunde Punkte bleiben isoliert. Der Abschlussowner löscht nichts und startet keine Restores. Reconciliation nach Neustart erfolgt ausschließlich mit frischer Prüfung gegen das tatsächliche Repository, niemals aus historischen Boxen.
7. Gegenmaßnahmen und Alternativen: genaue Tag-/ID-Bindung verhindert die Fremdadoptierung; Fencing hält widersprüchliche Zustände; die Transaktionsprüfung verhindert veraltete Claims. Verworfen: Erfolg aus Agenten-JSON, automatische Lockfreigabe nach Timeout, Erfolg aus Exitcode oder aus einer einzelnen Snapshotbeobachtung.
8. Restrisiken: reale mTLS-/Append-only-/Quoten-/Plattformqualifikation und Ausfalltests bleiben v1-Gates. Der verwaltete Dienst ist ein ausdrückliches Opt-in und keine Produktfreigabe; `backup_ready` bleibt gesperrt.

## Nachweis und Freigabe

- Funktionale RED→GREEN-Regressionen zuerst: ohne Beleg kein Commit; genaue Snapshot-Bindung verweigert fremde Ausführungen; Dispatch-/Epochen-/Beobachtungs-Negative; Fencing bei Widerspruch; Neustart/Reconciliation ohne Doppelbeleg; keine Lockfreigabe bei Unklarheit.
- Plattformunabhängige Go-Tests sind auf Windows ausführbar. Die native Engineprüfung erfolgt ausdrücklich opt-in im isolierten Labor (Linux); auf dieser Maschine nicht ausführbar und als fehlender Nachweis dokumentiert.
- CI bleibt wegen der dokumentierten Konto-/Ausgabenlimit-Abweisung ohne Nachweis; der tägliche Cron holt den Nachweis nach Limit-Reset nach.
- Keine Produktfreigabe, kein `backup_ready`, kein öffentlicher Endpunkt und keine UI-/API-Aktivierung aus diesem Baustein.
