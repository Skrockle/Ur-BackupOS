# Nie gestartete Wiederherstellung sperrt nur ihren Rechner

## Kontext

- 28. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: umgesetzt, vom Projektinhaber am 28. Dezember 2026 entschieden („Ja, nur den betroffenen“).
- Betroffene Anforderungen: REQ-JOB-001, REQ-JOB-003, SEC-011, SEC-012. Issues #33, #17. Ergänzt die [Sperre je Rechner](2026-12-27-plan-recovery-limits.md).

Endet nur der Server, während eine Wiederherstellung vorbereitet wird, sperrte das bisher alle Rechner bis zum Neustart der Maschine. Im Labor kam das unter Last vor.

## Entscheidung

Nur der betroffene Rechner bleibt gesperrt, wenn belegt ist, dass nie ein Prozess gestartet wurde. Alles muss zugleich gelten:

- Der Auftrag ist offen, ohne Abschluss, und Reservierung und Bestätigung der Zielbox gehören genau zu ihm, seinem Plan, Versuch und Ziel.
- Im Journal liegen nur Reservierung und Bestätigung. Es gibt keinen Startbeleg, auch keinen halben.
- Die Zielbox ist die reservierte und leer.
- Die Reservierung nennt die Kennung des Systemstarts. Ältere Reservierungen ohne Kennung sperren weiter alle.

**Warum das ein Beweis ist:** `ExecuteRestoreProcess` schreibt den Startbeleg vollständig und dauerhaft, liest ihn zurück und gibt erst danach die Zielbox an einen Prozess. Beim nächsten Start hält der neue Server die exklusive Sperre des Laufzeitverzeichnisses; der alte kann also nichts mehr nachreichen. Fehlt der Beleg, lief nichts.

Der Abstand zwischen Startbeleg und tatsächlichem Prozessstart zählt als gestartet und sperrt weiter alle. Ebenso ein Abbruch, bevor die Zielbox bestätigt ist.

Der Auftrag bleibt „Abgleich erforderlich“. Er wird nicht wiederholt. Frei gibt ihn der [Knopf](2026-12-27-restore-abandon-button.md).

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Zuordnung von Wiederherstellungen, Sperren, Sicherungspunkte.
2. **Vertrauensgrenzen:** unverändert, keine Eingabe von Rechnern oder Browsern.
3. **Angreifer/Fehler:** Wer das private Journal des Dienstes ändern kann, kann schon heute alles sperren oder Belege fälschen. Beschädigte oder fremde Einträge sperren weiter alle.
4. **Rechte und Secrets:** keine neuen.
5. **Datenerhalt:** Die Prüfung liest nur. Ziel und Sperren bleiben.
6. **Wiederherstellung:** Format und Schema bleiben gleich. Rückfall: Bedingung wieder an die Startkennung binden.
7. **Alternativen:** Automatisch wiederholen verworfen, weil jede Wiederherstellung eine bewusste Handlung bleibt. Laufende Prozesse suchen verworfen, weil eine Momentaufnahme kein Beleg ist.
8. **Restrisiko:** Die Reihenfolge Startbeleg vor Prozessstart ist jetzt Teil des Schutzes. Ein Test beobachtet sie am echten Prozess.

## Nachweis und Freigabe

- `internal/restic`: vorher rot. Gegenproben: Startbeleg vorhanden, auch mit laufendem Prozess im Zielordner; halber Startbeleg; Prozessbeleg ohne Start; Zielordner nicht leer, ersetzt oder fehlend; beschädigte oder halbe Reservierung und Bestätigung; fremder Eintrag; anderer Auftrag oder andere Anfrage.
- `internal/nativelab` mit restic 0.20.0: Serverende vor dem Start sperrt nur den Plan, nach dem Startbeleg alle. Sobald der Prozess sichtbar ist, liegt der Startbeleg vollständig vor.
- Labor am 28. Dezember 2026 (QEMU-Appliance, synthetische Daten): Server zwischen Bestätigung der Zielbox und Startbeleg mit SIGKILL beendet, Maschine nicht neu gestartet. Nur der betroffene Rechner war gesperrt, eine neue Wiederherstellung des anderen lief währenddessen und gelang. Nach dem Knopf lief der betroffene wieder.
- Keine Betriebsfreigabe.
