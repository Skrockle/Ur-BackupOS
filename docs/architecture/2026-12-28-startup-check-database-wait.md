# Warten auf die Datenbank sperrt keine Rechner mehr

## Kontext

- 28. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: umgesetzt.
- Betroffene Anforderungen: REQ-JOB-001, REQ-JOB-003, SEC-011, SEC-012. Issues #33, #54. Ergänzt die [Zeitgrenze je Plan](2026-12-27-plan-recovery-limits.md).

Ein Start sperrte einmal alle Rechner, ohne dass etwas beschädigt war. Ein Neustart des Dienstes genügte.

**Ursache:** Die tägliche Kopie der Einstellungen hielt die Datenbank fest, solange sie lief. Ist sie beim Start fällig, wartet die Startprüfung auf sie. Jeder Zugriff brach nach fünf Sekunden ab, und die Prüfung wertete das als Schaden.

## Entscheidung

1. **Die Kopie hält niemanden mehr auf.** Sie liest über eine eigene Verbindung einen festen Stand der Datenbank. Änderungen währenddessen gehen durch und stehen nicht in der Kopie. Das Schließen der Datenbank wartet auf das Ende der Kopie.
2. **Die Startprüfung wartet so lange, wie ihr Plan Zeit hat.** Reicht das nicht, gilt der Plan als langsam: Er bleibt gesperrt und wird erneut geprüft, die anderen arbeiten.
3. **Auftragsplanung und Vergabe warten länger als fünf Sekunden,** höchstens 30. Ihr Abbruch beendet alle Aufträge. Bei der Vergabe bleibt mindestens die halbe Laufzeit der Zuteilung übrig; ist sie kürzer als zehn Sekunden, gilt die alte Grenze.

Unverändert: Jeder andere Fehler sperrt weiter alle Rechner, auch ein Zugriff, der aus einem anderen Grund als der Zeit scheitert. Alle übrigen Zugriffe behalten fünf Sekunden.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Steuerzustand, Kopie der Einstellungen, Sperren offener Aufträge.
2. **Vertrauensgrenzen:** unverändert. Kein Eingang von Rechnern oder Browsern bestimmt die Wartezeit.
3. **Angreifer/Fehler:** Eine dauerhaft blockierte Datenbank führt nach Ablauf der Zeit weiter zur Sperre. Abbruch und Platzmangel während der Kopie veröffentlichen wie bisher nichts.
4. **Rechte und Secrets:** Die eigene Verbindung kann nur lesen. Speicherort und Rechte der Kopie bleiben gleich.
5. **Datenerhalt:** Die Kopie entsteht in einer Lesetransaktion und wird danach vollständig geprüft. Solange sie läuft, wächst das Schreibprotokoll der Datenbank um die Änderungen dieser Zeit.
6. **Wiederherstellung:** Schema und Format der Kopie bleiben gleich, die Rückkehr zur alten Version ist möglich.
7. **Alternativen:** Nur die Grenze zu erhöhen verworfen, weil Rechner und Oberfläche weiter auf die Kopie warten. Zeitfehler allgemein als „langsam“ zu werten verworfen, weil das echte Fehler verdecken kann.
8. **Restrisiken:** Eine Datenbank, die aus anderen Gründen länger als 30 Sekunden hängt, beendet weiterhin alle Aufträge.

## Nachweis und Freigabe

- `internal/state`: Änderung und Lesen während der Kopie, Kopie zeigt nur den Stand vom Beginn, Schließen wartet; vorher fehlgeschlagen. Zeitgrenze mit und ohne eigene Frist.
- `internal/jobs`: Die Startprüfung gibt ihre ganze Zeit weiter; vorher fehlgeschlagen. Schaden sperrt weiterhin alle (bestehende Tests).
- Labor am 28. Dezember 2026 (QEMU-Appliance mit RustFS, drei Rechner, Datenbank 125 MB, synthetische Daten): Starts mit fälliger Kopie, gedrosselt auf 40 % oder 25 % einer CPU oder auf 8 MB/s beim Schreiben. Alter Stand `9baf49f`: 3 von 8 Starts sperrten alle Rechner. Mit der Korrektur: 0 von 10, die Kopie entstand jedes Mal.
- Zwei der drei Sperren meldeten nicht den Zeitablauf, sondern „native execution unavailable“. Laut Code verdeckt so der Zugriff auf einen Wiederherstellungsauftrag den Zeitablauf; einzeln belegt ist das nicht.
- Keine Betriebsfreigabe.
