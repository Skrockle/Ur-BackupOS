# AP05/AP19: Unterbrochene Rechnersicherung beenden (#17, #33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: **entschieden und umgesetzt**. Justus hat am 27. Dezember 2026 auf die Frage „Soll eine unterbrochene Sicherung automatisch neu starten?“ „Automatisch, höchstens dreimal“ gewählt (Möglichkeit A). Gilt für die Pläne der Appliance.
- Problem: Wird eine Rechnersicherung unterbrochen, bleibt ihr Auftrag für immer offen und hält die Sperre auf Quelle und Repository. Der Rechner wird nicht mehr gesichert, bis jemand eingreift. Einen Weg zum Eingreifen gibt es für Sicherungen nicht; `restore-abandon` schließt nur Wiederherstellungen.
- Ergänzt den [Abschlussvertrag](2026-11-03-agent-job-completion.md), den [Belegvertrag](2026-11-30-agent-completion-evidence-contract.md) und den [Dispatch-Owner](2026-12-03-agent-dispatch-owner.md).

Vier Auslöser, gefunden im Quelltext und teils im Labor:

| Auslöser | Vorher |
| --- | --- |
| Server startet während der Sicherung oder der Nachprüfung neu | „Abgleich erforderlich“ ohne Ende. Im Labor beobachtet, obwohl der Rechner das Ende gemeldet hatte und beide Sicherungspunkte vorhanden waren. |
| Rechner meldet einen Fehler (`failed`) | Der Server wertet nur `ended` aus und verlängert die Frist weiter: 24 Stunden „Läuft“, dann „Abgleich erforderlich“. |
| Verbindung reißt ab, der Rechner bricht selbst ab | wie `failed` |
| Rechner kommt nie wieder | wie `failed`; der Abgleich wird für einen abwesenden Rechner gar nicht erst versucht |

## Wann das Ende belegbar ist

Drei mögliche Belege, keiner davon ist die Aussage des Rechners allein:

1. **Der Rechner beendet sich selbst.** Der Agent fragt den Auftrag jede Sekunde ab. Fehlt die Antwort oder der Auftrag, oder läuft die zuletzt bestätigte Frist ab (30 Sekunden), stoppt der Launcher die eigene Prozessgruppe. Das begrenzt einen gesunden Agenten, beweist beim ausgefallenen Rechner aber nichts.
2. **Der Rechner meldet sich wieder.** Der Launcher-Beleg über die ruhende Prozessgruppe bleibt heute auf dem Rechner, und nach einem Serverneustart nimmt der Server Meldungen zur alten Ausführung nicht mehr an. Ein Rechner, der nie zurückkommt, liefert diesen Beleg nie.
3. **Der Server schließt den Zugang zum Repository.** Der Rechner erreicht den Speicher nur durch den Server und hat keinen Speicherschlüssel. Lässt der Server für diese Ausführung nichts mehr durch, kann sie nichts mehr schreiben, egal in welchem Zustand der Rechner ist.

Entscheidung: Beleg 3 entscheidet, Beleg 1 bestimmt die Wartezeit, Beleg 2 ist nicht nötig. Vorher prüfte der Zugang nur Rechner und Repository, nicht die Ausführung. Das ist die wesentliche neue Schutzfunktion:

- Der Agent nennt dem Server bei jedem Repositoryzugriff die Ausführung.
- Der Server lässt nur die eine Ausführung durch, deren Auftrag läuft, deren Frist gilt und deren Schlüssel freigegeben wurde.
- Nach dem Schließen wartet er laufende Anfragen dieser Ausführung ab. Ein Neustart des Servers beendet sie ohnehin.

## Ablauf

1. Der Server verlängert die Frist nur, solange der Rechner den Auftrag abfragt. Bleibt er fünf Minuten still oder meldet `failed`, endet die Verlängerung. Nach einem Serverneustart gilt die alte Frist als beendet.
2. Zugang für diese Ausführung schließen, laufende Anfragen abwarten.
3. Entscheiden, dauerhaft und in einer Transaktion:

| Letzte gespeicherte Meldung | Sicherungspunkt | Ergebnis |
| --- | --- | --- |
| `ended` | fertig, Liste der Dateien stimmt überein | **erfolgreich**, nach derselben Prüfung wie ohne Neustart |
| `ended` | fehlt oder stimmt nicht | nicht erfolgreich |
| etwas anderes oder keine | fertig | nicht erfolgreich, weil das Ende der Sicherung nie gemeldet wurde |
| etwas anderes oder keine | halb oder keiner | nicht erfolgreich |

4. „Nicht erfolgreich“ löst die Sperre und nutzt die vorhandene Zählung: neuer Versuch mit neuer Ausführungskennung, nach dem dritten Versuch „fehlgeschlagen“. Der neue Versuch startet erst, wenn sich der Rechner wieder meldet.

**Kein falsches „erfolgreich“:** Erfolg gibt es nur mit `ended` und bestandener Prüfung. Kann der Server gerade nicht prüfen, etwa weil der Speicher fehlt, bleibt der Auftrag offen und wird später geprüft.

**Keine doppelten Läufe:** Es gibt je Rechner höchstens eine Ausführung mit offenem Zugang. Ein übrig gebliebener alter Lauf erhält keine Antwort mehr und kann den neuen nicht stören.

**Halber Sicherungspunkt:** Es gibt keinen Punkt, nur Datenblöcke. Der nächste Lauf verwendet sie weiter, die spätere Bereinigung entfernt den Rest.

**Fertiger, unbestätigter Sicherungspunkt:** Er bleibt im Repository, erscheint aber nicht als Wiederherstellungspunkt. Die neue Ausführung hat eine andere Kennung und kann nicht mit ihm verwechselt werden. Nichts wird deswegen gelöscht.

**restic-Lock:** Ein abgebrochener Lauf lässt seinen Lock liegen. Der blockiert keine neue Sicherung. Auch eine beim Neustart abgebrochene Prüfung des Servers hinterlässt einen. Bisher wartete die nächste Prüfung, bis diese Locks 30 Minuten alt waren; im Labor stand der zweite Versuch deshalb weiter auf „Läuft“, obwohl er fertig war. Jetzt schließt der Server den Zugang schon, wenn der Rechner das Ende meldet, und wartet dessen Anfragen ab. Danach gehört kein geteilter Lock mehr zu einem laufenden Schreiber, und er hält die Prüfung nicht auf. Für exklusive oder unlesbare Locks und ohne geschlossenen Zugang bleibt es bei 30 Minuten. Der Server entfernt fremde Locks weiterhin nicht. Bereinigungen, die alleinigen Zugriff brauchen, sind hier nicht behandelt.

**Endgültig ausgefallener Rechner:** Sein Auftrag endet nach etwa fünf Minuten statt nie. Der neue Versuch bleibt wartend, bis der Rechner wiederkommt oder der Plan entfernt wird. Er sperrt keine anderen Rechner.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: ehrlicher Zustand der Sicherungen, Repository, Sperren, Schlüsselfreigabe.
2. Vertrauensgrenzen: Der Server vertraut weder einer Meldung noch dem Schweigen des Rechners. Er stützt sich auf den von ihm selbst geschlossenen Zugang.
3. Angreifer/Fehler: Ein übernommener Rechner kann eine Ausführung nennen, aber nur die eigene laufende öffnet den Zugang. Ein aus dem Schlaf erwachter Rechner sendet ins Leere. Absturz des Servers zwischen den Schritten: Der Zugang ist nach dem Start zu, die Entscheidung wird wiederholt.
4. Rechte und Secrets: keine neuen. Jeder Versuch erhält eine eigene einmalige Schlüsselfreigabe.
5. Datenerhalt: Es wird kein Sicherungspunkt und kein Lock gelöscht.
6. Wiederherstellung: Bestätigte Punkte bleiben unberührt.
7. Alternativen: nur Wartezeit ohne geschlossenen Zugang verworfen, weil Zeit kein Prozessende beweist. Warten auf den Launcher-Beleg verworfen, weil er beim ausgefallenen Rechner nie kommt.
8. Restrisiken: Ältere Agenten nennen keine Ausführung und müssen erneuert werden. Ein guter Lauf, dessen Ende nicht mehr gemeldet wurde, wird wiederholt. Der Agent bricht schon bei einer einzigen ausgebliebenen Antwort ab; auch das zählt als Versuch. Ob er bis zum Ablauf der Frist weiter versuchen soll, ist gesondert zu klären. Ein Objekt, das der Speicher beim Schließen gerade noch annimmt, kann danach erscheinen; es gehört zu keinem bestätigten Punkt und bleibt ungenutzt liegen.

Berührte festgeschriebene Regeln:

- `AGENTS.md`: „unklare Sperren … oder unbekannter Jobzustand führen zu Blockierung/Abgleich“. Die Sperre wird jetzt gelöst, aber erst mit dem Beleg des geschlossenen Zugangs.
- [Dispatch-Owner](2026-12-03-agent-dispatch-owner.md): Eine Ausführung mit freigegebenem Schlüssel oder gemeldetem Fortschritt wird bisher nie erneut eingereiht.
- `AgentCompletionCandidates`: prüft nur Ausführungen, die im laufenden Serverstart zugeteilt wurden.

## Umsetzung

- `restgateway.Gateway.Admit` fragt bei jeder Anfrage nach der Ausführung aus dem Kopf `X-Urbackupos-Execution`. Ohne oder mit anderer Ausführung antwortet der Server 403.
- `internal/server/agent_interrupted.go`: `admit` lässt nur die Ausführung durch, die dieser Serverlauf zugeteilt hat, verlängert und deren Schlüssel er ausgegeben hat. `shutOut` schließt sie für immer und meldet, ob noch eine Anfrage läuft. `settle` entscheidet danach.
- Meldet sich ein Rechner nach einem Stromausfall schnell zurück, fragt er für dieselbe Ausführung ein zweites Mal nach dem Schlüssel. Er bekommt keinen; der Server beendet die Ausführung und wartet nicht fünf Minuten.
- `Store.ResolveAgentInterrupted` löst Sperre und Auftrag in einer Transaktion und hält die Ursache fest. Ein gemeldetes `ended` wird nur nach der Prüfung freigegeben. Das Ergebnis „erfolgreich“ kann diese Funktion nicht erzeugen.
- `interruptedAttempts` (3) ist die einzige Stelle für die Zahl der Versuche. 1 bedeutet: kein automatischer neuer Versuch, erst der nächste Termin.
- `restic.ErrNotCompleted` trennt „vollständig gelesen, Sicherungspunkt fehlt oder weicht ab“ von „konnte nicht prüfen“. Nur das Erste gibt einen neuen Versuch.
- Agent: Ein Ende wird jetzt auch gemeldet, wenn die Sicherung länger dauert als die Frist des ersten Angebots (30 Sekunden). Vorher verwarf der Agent diese Meldung selbst, und der Auftrag blieb offen. Eine verlorene Endmeldung wiederholt er, solange der Server den Auftrag noch anbietet. Startet die Sicherung gar nicht erst, meldet er `failed`.
- Kein neues Schema. Die Regel gilt nur für Pläne der Appliance; das Entwicklungsprofil `agent_dispatch` verhält sich wie bisher.

## Nachweis und Freigabe

- Vorher rot: `TestInterruptedAgentBackupIsReleasedForANewAttempt`, `TestEndedAgentBackupIsCheckedAfterAServerRestart`.
- `TestInterruptedAgentBackupTakesThreeAttempts`, `TestReportedEndIsReleasedOnlyAfterTheCheck`, `TestRepositoryIsOpenOnlyForTheCurrentExecution` (alte Ausführung neben der neuen, laufende Anfrage hält die Freigabe auf), `TestReportedFailureAndSilenceEndTheRun`, `TestSilenceAfterTheReportedEndKeepsTheClaimForTheCheck`, `TestIncompleteBackupIsRepeatedOnlyWhenShutOut`, `TestBackendsServeOnlyTheAdmittedExecution`, `TestLostTerminalReportIsRepeatedWhileStillOffered`, `TestReportedEndClosesTheAccessBeforeTheCheck`, `TestSharedLocksEndWithTheClosedAccess`.
- Labor (qemu, Appliance-Image mit SELinux im Modus Enforcing, zweiter Rechner mit echtem Agenten, 900 MB Zufallsdaten, Platten gedrosselt), 27. Dezember 2026:

| Unterbrechung | Ergebnis |
| --- | --- |
| Appliance hart aus, etwa zwei Minuten nach Beginn | nach dem Start „Abgleich erforderlich“, dann von selbst zweiter Versuch mit neuer Ausführung. Die Abschlussprüfung hing zuerst an liegengebliebenen Sperren; mit geschlossenem Zugang als Beleg war der Auftrag 43 s nach dem Serverstart erfolgreich, vier alte Sperren lagen noch da |
| Rechner dreimal hart aus | jedes Mal neuer Versuch nach der Rückkehr, nach dem dritten „Fehlgeschlagen“, kein vierter, nie „Erfolgreich“ |
| Rechner eingefroren, nach der Freigabe aufgeweckt | nach fünf Minuten Schweigen freigegeben, zweiter Versuch mit neuer Ausführung. Er scheiterte nach 15 Minuten, siehe unten; der dritte war erfolgreich |

- Der zweite Versuch nach dem Einfrieren scheiterte am vollen Speicherlimit von 2 GB, das im Labor gesetzt war. Der Server meldet restic dafür nur „nicht erreichbar“ (502), restic wiederholt deshalb 15 Minuten lang. Nach dem Anheben des Limits lief derselbe dritte Versuch durch. Seither endet ein volles Limit nach einem Versuch mit eigenem Grund, siehe [Volles Speicherlimit](2026-12-27-quota-full.md).
- Keine Betriebsfreigabe.
