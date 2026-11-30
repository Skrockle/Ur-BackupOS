# AP05: Belegvertrag fuer den unabhaengigen Agentenabschluss

30. November 2026, Hermes; vorlaeufig entschieden. Gitea #8; betroffen REQ-CLIENT-001/002, REQ-JOB-001; SEC-006/011/012/017/018. Ergaenzt den [Abschlussvertrag vom 3. November](2026-11-03-agent-job-completion.md), das [Containment vom 24. November](2026-11-24-agent-completion-containment.md) und die [Observations-Barriere vom 29. November](2026-11-29-agent-completion-observation-barrier.md) und hebt deren Sperren nicht auf: Die automatische `agent_completion`-Profilaktivierung bleibt gesperrt, bis dieser Vertrag durchgaengig geprueft ist.

## Kontext und Status

- Problem: Seit der Observations-Barriere lehnt `Store.ResolveAgentCompletion` ab, wenn die letzte dauerhafte Beobachtung `failed` oder `awaiting_reconciliation` lautet. Der Runner (`internal/agentrun`) meldet aber nach jedem Laufende `awaiting_reconciliation` (Sequenz 2): Es existiert keine positive terminale Beobachtung, mit der ein sauber beendeter Lauf ueberhaupt abschlussfaehig waere. Umgekehrt blockiert ein Letztstand `scanning`/`uploading` (stiller Agentenausfall, z. B. Exit-3-Lauf ohne zugestellten Fehlerreport) den Abschluss nicht; das Containment vom 24. November nennt genau dieses Loch als Sperrgrund.
- Ausloeser: Containment 24.11., Restrisiko 7: Die Quarantaene verweigert den automatischen Owner bis zum versionierten und durchgaengig geprueften Belegvertrag.
- Bisherige Entscheidungen: kein Erfolg aus Agenten-JSON (03.11.), Profilsperre vor Stateoeffnung (24.11.), atomare Negativpruefung in der Resolve-Transaktion (29.11.).

## Optionen und Entscheidung

1. Status quo — verworfen: saubere Laeufe bleiben dauerhaft `reconciling`; stille Fehlerlaeufe bleiben abschlussfaehig.
2. Erfolg aus Agentenmeldung ableiten — bleibt verworfen (03.11.): keine Erfolgsphase im Statusprotokoll, kein Outcome-Import.
3. Zeitfenster- oder Quieszenzwarten — verworfen (bereits 29.11.): verlagert das Fenster und beweist kein Prozessende.
4. Gewaehlt: terminale Prozessend-Beobachtung `ended` als notwendige Admission:
   - Wire: `agentwire.DecodeStatus` akzeptiert zusaetzlich die Phase `ended` (ohne `error_code`). Der Agent meldet sie nach beobachteter Beendigung seiner Launcher-Prozessgruppe; sie importiert keinen Ausgang und begruendet keine Erfolgsautoritaet.
   - Runner: `Execution.Wait()` ohne Fehler meldet `ended` (Sequenz 2); `Wait()` mit Fehler meldet `failed` mit `error_code=native_failure` (Sequenz 2). `awaiting_reconciliation` bleibt Rueckzugswert fuer ein Ende ohne belastbare Prozessbeobachtung (Watchdog-/Kontextschnitt).
   - Aufzeichnung: `ended` ist nicht terminal fuer Nachfolgemeldungen; ein spaeterer `failed` mit hoeherer Sequenz wird weiterhin aufgezeichnet und sperrt (Verteidigung in Tiefe zur Barriere). Nach `ended` werden nur noch `failed`-Korrekturen angenommen. Nach `ended` erhaelt dieselbe Ausführung keine neue Grant-Ausgabe mehr (kein Zweitlauf nach Agentenneustart).
   - Admission: `Store.ResolveAgentCompletion` erfordert, dass die letzte dauerhafte Beobachtung der Ausführung exakt `ended` ist; fehlend, `scanning`, `uploading`, `failed`, `awaiting_reconciliation` oder unlesbar fencen. Die Enumeration `AgentCompletionCandidates` filtert auf `ended`.
   - Erfolg bleibt die Kombination: unabhaengige native Verifikation (Identitaet, Digest, Locks) UND terminale `ended`-Beobachtung UND die bestehenden Claim-/Epochenpruefungen, atomar in der Resolve-Transaktion.

Schnittstellen: kein Schemawechsel (Beobachtungs-JSON bleibt wie vorhanden); `agentwire.Status` erhaelt eine Phase; keine neuen Endpunkte, Rechte oder Secrets. Commitowner bleibt allein der Server.

## Verpflichtende Sicherheitsbewertung

1. Schutzgueter: unverändert — Job-/Punktzustand, Snapshotreferenz, Ressourcenlocks, Dispatchbeobachtung, Claim/Epoche.
2. Vertrauensgrenzen: `ended` ist eine unvertrauenswuerdige Beobachtung; sie kann nur zulassen, nie committen. Der Agent kann `ended` faelschen — das aendert seine Faehigkeiten nicht: Er haelt waehrend des Laufs ohnehin das Repositorypasswort und kann beliebige identitaetsgebundene Snapshots erzeugen; die serverseitige Verifikation prueft Identitaet, nicht Inhalt. Der Vertrag schliesst den stillen FEHLSCHLAG (fehlender Report), nicht den kompromittierten Agenten.
3. Angreifer/Fehler: Exit-3-Lauf ohne Report bleibt bei `scanning` haengen und wird gefencet (zuvor: Commit moeglich); Exit-3 mit Report blockt bestaehend; sauberer Lauf committet nur mit `ended` plus verifiziertem Snapshot. Ein `Wait`-Fehler nach inhaltlich gutem Backup (z. B. Supervisionsfehler) meldet `failed` und wird konservativ gefencet — dokumentierte Grenze, kein Datenverlust.
4. Rechte und Secrets: unverändert; die Grant-Verweigerung nach `ended` verhindert einen Zweitlauf derselben Ausfuehrung.
5. Datenerhalt: Commitgrenze bleibt `Store.ResolveAgentCompletion`; keine Lockfreigabe bei Unklarheit; Teilabschluesse bleiben `reconciling`.
6. Wiederherstellung: unberuehrt; keine Aenderung an Punkten, Zielen oder Restorepfaden.
7. Gegenmassnahmen: positives Terminalereignis statt Schluss aus Schweigen (commit-on-silence geschlossen); spaete `failed`-Korrektur bleibt moeglich und sperrt. Verworfen: Erfolgsphase im Agenten-JSON, Wartezeiten, Re-Enumeration als Ersatz.
8. Restrisiken: gefaelschtes `ended` eines kompromittierten Agenten (Grenze wie Punkt 2); alte Agenten ohne `ended`-Meldung bleiben dauerhaft gefencet (bewusste Migration ueber ein Agentenupdate); nativer VM-Laufzeitnachweis und Reaktivierung der Profilaktivierung bleiben offen. Keine Produktfreigabe.

## Nachweis und Freigabe

- State-Ebene (RED zuerst): Letztstand `scanning` blockt den Resolve (kehrte die bisherige Progress-freigabe gezielt um); Letztstand `ended` erlaubt den Resolve mit verifiziertem Snapshot; `failed`/`awaiting_reconciliation` blocken bestaehend; spaetere `failed`-Sequenz nach `ended` blockt; nach `ended` wird keine Fortschrittsbeobachtung mehr angenommen.
- Wire: `DecodeStatus` akzeptiert `ended` ohne `error_code` und lehnt es mit `error_code` ab.
- Runner: sauberes `Wait` meldet `ended`, `Wait`-Fehler meldet `failed`/`native_failure` (jeweils Sequenz 2); identische Wiederholung bleibt akzeptiert.
- Dienst-Ebene: Verifier mit `ended` committet; Verifier ohne terminale Beobachtung laesst den Claim gefencet.
- Offen: nativer Laufzeitnachweis auf der Labor-VM, eigenstaendige Entscheidung zur Reaktivierung der Profilaktivierung, Produktrestore, Produktfreigabe. Die Entscheidung bleibt vorlaeuufig, solange diese Punkte offen sind.
