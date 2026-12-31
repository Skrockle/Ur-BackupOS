# Seite „Vorgänge“ und Zahl in der Kopfleiste

## Kontext und Status

- 31. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Refs #33, #54.
- Auslöser: Es gab keine Ansicht für offene Aufgaben und laufende Prozesse. „Aufträge“ kennt nur Backup, Wiederherstellung und Prüfungen; Pool, Update, Konfiguration und Neustart standen jeweils nur auf ihrer eigenen Seite.
- Betroffen: `internal/server` (`browser_activity.go`, `activity.html`, Kopfleiste, Menü), `internal/state` (zwei nur lesende Abfragen).

## Optionen und Entscheidung

- **Eigene Tabelle für Vorgänge:** verworfen. Ein zweiter Zustand neben Aufträgen und Statusdateien kann abweichen, etwa nach einem Absturz.
- **Gewählt: Die Seite sammelt den vorhandenen Zustand** und speichert nichts. Quellen: Aufträge (Backup, Wiederherstellung, Kopie, Prüfung, Aufräumen, Katalog), Statusdatei des Poolhelfers, Suche, Laden und Schritte des Updates, angeforderter Neustart, Konfiguration sichern und zurückspielen, Netzwerkprobe, bereitgelegte Ausstellung. „Zuletzt beendet“ liest für Systemänderungen das Protokoll (`system.completed`).
- **Listen:** Läuft, Wartet, Zuletzt beendet, je höchstens 30 Einträge; jeder führt zur Seite seines Vorgangs. Prozent nur beim Laden, Schritt nur bei Pool und Update, sonst Beginn und Dauer.
- **Beginn eines Auftrags:** Der Server merkt sich im Speicher, wann er die Arbeit ausgegeben hat. Nach einem Neustart läuft kein Auftrag weiter, deshalb braucht es keine Schemaänderung. Ohne bekannten Beginn bleibt die Stelle leer.
- **Kopfleiste:** Zahl der laufenden Vorgänge auf jeder Seite, aus derselben Funktion wie die Seite. Unter 1280 px stehen Suche, Darstellung und Abmelden als Symbole mit Namen für Vorleseprogramme.
- **Menü:** „Vorgänge“ und „Aufträge“ stehen unter Übersicht. „Aufträge“ bleibt die vollständige Liste mit Filter.
- **Diagnosebericht:** Er entsteht innerhalb eines Seitenaufrufs und erscheint deshalb nicht.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Namen von Rechnern und Zielen, Systemzustand. Keine Schlüssel, Seriennummern oder Pfade.
2. Vertrauensgrenzen: unverändert, keine neue Schreibstelle.
3. Angreifer/Fehler: Ein Konto könnte über die Sammelseite oder die Zahl Fremdes sehen. Aufträge prüft deshalb derselbe Rechteprüfer wie die Auftragsliste (`ReadObject` für Rechner und jedes Ziel); Pool verlangt das Speicherrecht, alles am System das Verwaltungsrecht. Die Zahl entsteht nach dieser Prüfung.
4. Rechte: keine neuen.
5. Datenerhalt: nicht betroffen, beide Abfragen laufen in einer nur lesenden Transaktion.
6. Wiederherstellung: Im Recoverybetrieb fehlen die Systemvorgänge, wie ihre Seiten.
7. Gegenmaßnahmen: Ist der Zustand nicht lesbar, fehlt die Zahl; sie zeigt dann nicht 0.
8. Restrisiken: Eine zusätzliche kleine Abfrage je Seitenaufruf, begrenzt auf offene Aufträge.

## Nachweis und Freigabe

- Tests: Rechte je Rolle auf der Seite und in der Zahl, laufend/wartend/beendet, Beginn eines Auftrags bis zu seinem Ende, Menü je Rolle.
- Browserproben: laufendes Backup, Poolanlage und Laden eines Updates erscheinen auf „Vorgänge“, die Zahl folgt ohne Neuladen; 360 bis 1440 px, vier Farben, hell und dunkel, axe ohne Befund.
- Offen: Lauf in qemu am Ende des Stapels.
