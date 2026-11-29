# AP05: Negativbeobachtung sperrt den Agentenabschluss atomar

29. November 2026, Hermes; vorläufig entschieden. Gitea #8; betroffen REQ-CLIENT-001/002, REQ-JOB-001; SEC-006/011/012/017/018. Ergänzt den [Agentenabschlussvertrag vom 3. November](2026-11-03-agent-job-completion.md) und die [vorläufige Abschlusssperre vom 24. November](2026-11-24-agent-completion-containment.md); ersetzt beide nicht.

## Kontext und Status

- Problem: Der unabhängige Abschlussowner enumeriert seine Kandidaten in einem Durchlauf (`AgentCompletionCandidates`) und prüft anschließend das native Repository. Zwischen Enumeration und `Store.Resolve` liegt ein freies Fenster. Eine in diesem Fenster gespeicherte negative Agentenbeobachtung (`failed`, `awaiting_reconciliation`) wurde bisher nicht mehr gelesen: der Kandidat war zu diesem Zeitpunkt gültig, danach wurde trotzdem `Status: Committed` geschrieben.
- Auslöser: die am 23. November mit dem produktiven Agentclient reproduzierte Race (Issue-Kommentar 897): Exit-3-Lauf, partieller nativer Snapshot, Fehlerreport über mTLS, dennoch serverseitiger Erfolg. Bislang war nur die automatische Aktivierung des Profils gesperrt, nicht die Race selbst behoben.
- Bisherige Entscheidung: `agent_completion` ist ein read-only Verifikationsowner; `Store.Resolve` bleibt alleiniger Success-/Unlock-Owner; Agentenstatusmeldungen sind unvertrauenswürdige Beobachtungen ohne Outcome-Autorität. Diese Entscheidung präzisiert ausschließlich die Ablehnungsseite: eine negative Beobachtung darf einen Abschluss **sperren**, sie begründet niemals einen Erfolg.

## Optionen und Entscheidung

1. Status quo beibehalten — verworfen: das Fenster bleibt offen, der dokumentierte RED-Fall bleibt bestehen.
2. Erfolg aus Agentenmeldungen ableiten — bleibt verworfen (bestehende Entscheidung vom 3. November).
3. Re-Enumeration unmittelbar vor dem Resolve — verworfen: verlagert das Fenster nur, der Prüfzeitpunkt liegt weiterhin außerhalb der Resolve-Transaktion.
4. Gewählt: additive, fail-closed Admission **innerhalb** der Resolve-Transaktion (`Store.ResolveAgentCompletion`): dieselbe `checkedClaim`-Prüfung, danach ein erneutes Lesen der authentifizierten Dispatchzeile (Execution, Job, Policy, Owner-Epoche) und ihrer Beobachtung. Die Transaktion wird abgelehnt, wenn die letzte Beobachtung `failed` oder `awaiting_reconciliation` lautet, die Dispatchzeile fehlt, einer fremden Epoche gehört, keine gültige Identität trägt oder nicht dekodierbar ist. Fortschrittsbeobachtungen (`scanning`, `uploading`) ändern nichts.

Schnittstelle: `Store.Resolve` bleibt unverändert für alle anderen Owner; der Agentenabschlussdienst ruft ausschließlich `Store.ResolveAgentCompletion` auf. Kein neues Schema, kein neues Feld, keine neue Secret-/Netzwerkberechtigung; die vorhandenen Dispatchdaten werden nur gelesen.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Job-/Punktzustand, Snapshotreferenz, Ressourcenlocks, Dispatchbeobachtung, Claim/Epoche.
2. Vertrauensgrenzen: Der Agent meldet Beobachtungen über den bestehenden authentifizierten Statusweg; seine Meldung kann nur blockieren, nie committen. Der Server bleibt Commitowner.
3. Angreifer/Fehler: Ein kompromittierter Agent kann weiterhin keinen Erfolg erzeugen; er kann einen Abschluss zusätzlich verhindern (Übervorsicht statt Schutzverlust). Fehlende oder korrupte Dispatchbelege fencen den Abschluss. Nicht betroffen: Restore-, Katalog- und lokale Jobpfade, die `Resolve` weiterhin direkt nutzen.
4. Rechte und Secrets: unverändert; keine neuen Lesepfade, keine Ausgabe von Beobachtungsinhalten in Fehlern oder Logs.
5. Datenerhalt: Die Commitgrenze bleibt `Store.Resolve`; die Sperre verhindert nur, dass eine negative Beobachtung überschrieben wird. Keine Lockfreigabe, kein Löschen, kein erneuter Versuch.
6. Wiederherstellung: unberührt; keine Änderung an Punkten, Zielen oder Restorepfaden.
7. Gegenmaßnahmen: atomare Negativprüfung im abschließenden Transaktionsschritt und fail-closed bei Unlesbarkeit. Verworfen wurden Timing-Fenster, Wartezeiten und ein zweiter Abgleichdienst.
8. Restrisiken: Die Entscheidung belegt **keinen unabhängigen Vollständigkeits- oder Prozessendnachweis**. Ein Exit-3-Lauf, dessen negativer Report den Server nie erreicht, bleibt weiterhin nur durch die bestehende Profilsperre abgedeckt. Die automatische Aktivierung des Abschlussprofils bleibt deshalb gesperrt.

## Nachweis und Freigabe

- State-Ebene: neuerer negativer Report nach Enumeration blockiert den Commit (keine Referenz, Claim/Locks erhalten); Fortschrittsreport blockiert nicht; fremde Owner-Epoche und korrupte Beobachtung fencen.
- Dienst-Ebene: der produktive Abschlussdienst mit einem Verifier, der den Fehlerreport während der Prüfung speichert, committet nicht; die ungeprüfte `Resolve`-Variante committet im identischen Aufbau weiterhin (RED-Kontrolle).
- Offen: nativer Laufzeitnachweis auf der Labor-VM, unabhängiger Vollständigkeits-/Prozessendbeleg, Reaktivierung des automatischen Profils, Produktrestore, Produktfreigabe. Die Entscheidung bleibt vorläufig, solange diese Punkte offen sind.
