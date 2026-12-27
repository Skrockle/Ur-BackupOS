# Größe, Dauer und neu gespeicherte Menge je Backup

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen. Speicherung und Anzeige sind umgesetzt; der native Abschluss übergibt die Werte noch nicht, bis dahin steht überall „Unbekannt“.
- Betroffen: REQ-UI-002, REQ-OPS-003; SEC-011; `internal/state` (Schema 23), `internal/server`. Issues #33 und #54.
- Bisher speicherte ein Auftrag nur sein Ende. restic liefert Beginn, Ende, Größe, neu gespeicherte Menge und Dateizahl im Sicherungspunkt mit.

## Optionen und Entscheidung

1. *Bei jedem Seitenaufruf aus dem Repository lesen:* braucht Secrets und Sperren für eine Anzeige. Verworfen.
2. *Neue Spalten an `job_runs`:* die Tabelle trägt Sperren und Zustände, ihr Umbau berührt alle Fremdschlüssel. Verworfen.
3. *Eigene Tabelle `backup_stats` je Auftrag (gewählt):* wie `job_times` und `job_failures`, ohne Umbau vorhandener Daten.

Ablauf:

- `state.Outcome` hat den optionalen Zeiger `Stats` (`BackupStats`: Beginn und Ende in Unix-Sekunden UTC, `TotalBytes`, `AddedBytes`, `Files`). Fehlt er, ändert sich nichts.
- `Resolve` schreibt die Werte in derselben Transaktion, nur für ein gelungenes Backup. Negative Werte, ein Ende vor dem Beginn oder Zeiten außerhalb von 2000 bis 2200 gelten als fehlend; der Auftrag gelingt trotzdem.
- `Store.Snapshot` liefert sie als `Job.Stats`; der Nullwert heißt unbekannt.
- Die Oberfläche zeigt sie im Hinweis zum Raster, in der Rechnerliste, am Rechner und am Auftrag. `AddedBytes` heißt „neu gespeichert“ und ist die komprimierte Menge, nicht die übertragene.

## Sicherheitsbewertung

1. **Schutzgüter:** Steuerzustand und seine Aussagekraft. Keine Nutzdaten, Pfade oder Schlüssel.
2. **Vertrauensgrenzen:** Die Werte stammen aus dem Sicherungspunkt, den der Rechner schreibt. Ein übernommener Rechner kann sie fälschen.
3. **Angreifer und Fehler:** Falsche Werte täuschen höchstens die Anzeige. Erfolg, Freigabe und Aufbewahrung lesen sie nicht.
4. **Rechte und Secrets:** Sichtbar mit denselben Rechten wie der Auftrag. Keine neuen Rechte.
5. **Datenerhalt:** Die Migration legt eine Tabelle an und ändert keine vorhandene.
6. **Wiederherstellung:** Rettungsarchive aus Schema 4 bis 23 werden angenommen.
7. **Gegenmaßnahmen:** Prüfung vor dem Schreiben, dieselben Grenzen als CHECK in der Tabelle, feste Trennung von der Abschlussprüfung.
8. **Restrisiken:** Die Uhr des Rechners bestimmt Beginn und Ende; geht sie falsch, stimmt nur die Dauer.

## Nachweis

- Tests: plausible, fehlende und unplausible Werte ohne Einfluss auf den Ausgang; keine Werte an unbestätigten Versuchen; Migration aus 18 bis 22, Rettungsarchive aus 4 bis 12 und 19 bis 22; Anzeige mit und ohne Werte. Browserprobe mit synthetischen Aufträgen von 360 bis 1440 px.
- Offen: Werte aus einem echten Sicherungspunkt. Sie folgen mit dem Teil in `internal/restic`.
- Migration: ausdrücklich mit geprüfter Kopie wie bisher. Rückfall: Ältere Server öffnen Schema 23 nicht; dafür dient die Kopie vor der Migration.
