# Startprüfung liest jedes Repository nur einmal (#33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: umgesetzt. Ergänzt [Routervertrag](2026-10-30-adapter-routing.md) und [Restoreabschluss und Recovery](2026-10-31-restore-completion-recovery.md).
- Gefunden bei der Abnahme zur [Verzeichniskennung](2026-12-27-directory-identity.md): Nach zwei Starts standen alle Pläne auf „Aufträge gesperrt“.

**Ursache:** Beim Start prüft der Dienst jede fertige Wiederherstellung und las dafür jedes Mal den Bestand neu, mit fünf Aufrufen von restic. Alle Pläne zusammen hatten dafür eine Minute. Gemessen im Labor mit zwei Rechnern und sechs fertigen Wiederherstellungen: 30 Aufrufe, etwa 47 Sekunden. War die Maschine nach dem Einschalten etwas langsamer, reichte die Minute nicht. Ein Neustart half nicht, und jede weitere Wiederherstellung machte es schlimmer.

## Entscheidung

1. Innerhalb eines `Recover` wird jedes Repository eines Rechners einmal vollständig gelesen: Identität, Bestand, Prüfsummen. Gemessen am selben Bestand: 8 Aufrufe für zwei Rechner, unabhängig von der Zahl der Wiederherstellungen.
2. Jede Wiederherstellung wird weiter einzeln geprüft: eigener Punkt, eigener Auftrag, eigene Ausführung, Prüfsumme, Belege, Zielbox. Keine Prüfung entfällt.
3. Der gelesene Bestand gilt nur für diesen Aufruf. Eine Ausführung mit Claim liest immer frisch. Ein fehlgeschlagenes Lesen wird nicht gemerkt.
4. Die Grenze für alle Pläne zusammen steigt von einer auf fünf Minuten, das Höchstmaß des Runners.

Nicht geändert: Läuft die Zeit trotzdem ab, stehen weiter alle Pläne. Eine Grenze je Plan, die nur den langsamen Plan sperrt, oder ein eigener neuer Versuch würden die Ausnahme `jobs.ErrPlanFenced` und die Regel „Recovery ist einmalig“ erweitern. Beides sind Schutzregeln und brauchen eine Entscheidung des Projektinhabers. (Nachtrag: Sie ist am selben Tag gefallen, siehe [Zeitgrenze je Plan](2026-12-27-plan-recovery-limits.md).)

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Zuordnung fertiger Wiederherstellungen, Barriere vor dem ersten Auftrag.
2. Vertrauensgrenzen: unverändert; Zugangsdaten bleiben beim Dienst und werden seltener an restic gegeben.
3. Angreifer/Fehler: Ändert sich das Repository während der Startprüfung, sieht sie einen Stand statt mehrerer. Eine Löschung unmittelbar danach wäre auch vorher nicht aufgefallen. Vor jeder neuen Wiederherstellung wird der Punkt erneut geprüft.
4. Rechte und Secrets: keine neuen.
5. Datenerhalt: Es wird nur gelesen.
6. Alternativen: Nur die Grenze anheben verworfen, weil die Dauer weiter mit dem Verlauf wüchse. Fertige Wiederherstellungen überspringen verworfen, weil dann ein ausgetauschtes Ziel unbemerkt bliebe.
7. Restrisiken: Belege und Zielboxen werden weiter je Wiederherstellung gelesen.

## Nachweis und Freigabe

- `TestStartupReadsEachRepositoryOnce`: zwei Pläne mit je 50 Wiederherstellungen, ein Lesevorgang je Plan; fremder Punkt, fremder Auftrag, fremde Ausführung und offener Auftrag werden weiter abgelehnt.
- Im Image mit zwei Rechnern und sechs fertigen Wiederherstellungen gemessen: vorher 30 Aufrufe, nachher 8. Die Messung mit 50 steht am Issue #33.
- Keine Betriebsfreigabe.
