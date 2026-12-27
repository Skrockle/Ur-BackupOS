# Nachweis für Änderungen am System

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt, Baustein der [Systemverwaltung](2026-12-27-system-administration.md).
- Betroffen: REQ-UI-002, REQ-OPS-003; SEC-005, SEC-011, SEC-019; `internal/state` (Schema 22), `internal/auditwire`, `internal/server`, `cmd/urbackupos-network`. Issues #33 und #54.
- Bisher stand nur im Journal des Helfers, wer die Netzwerkeinstellung geändert hat.

## Optionen und Entscheidung

1. *Je Funktion eigene Aktionen im Schema:* braucht für jede weitere Systemfunktion eine Migration. Verworfen.
2. *Eigene Tabelle:* würde am unabhängigen Auditzeugen vorbeigehen. Verworfen.
3. *Zwei allgemeine Aktionen im vorhandenen Auditbuch (gewählt):* `system.requested` und `system.completed`. Was geändert wird, steht im Objekt, zum Beispiel `network-apply`, der neue Wert als Kennung im Vorgang, zum Beispiel `static-192-168-1-30-24`. Freitext ist nicht möglich.

Ablauf:

- Vor der Anfrage an einen Root-Helfer prüft `RequestSystemChange` Konto und Rechte erneut und schreibt den Eintrag. Gelingt das nicht, gibt es keine Änderung. Eine Anfrage ohne Recht wird als abgelehnt eingetragen.
- Der Helfer übernimmt das Konto in seinen Status. Der Server liest den Status beim Start und danach alle fünf Sekunden und trägt das Ergebnis mit `CompleteSystemChange` ein: übernommen, zurückgenommen, nicht bestätigt oder fehlgeschlagen.
- Derselbe Bericht zählt einmal. Berichte, die älter als 15 Minuten sind, werden nicht nachgetragen.
- Angeschlossen sind Netzwerk mit Ergebnis und Firewall mit der Anfrage. Das Ergebnis der Firewall folgt mit ihrem neuen Helfer. Weitere Systemfunktionen nutzen dieselben Aufrufe ohne neues Schema.

## Sicherheitsbewertung

1. **Schutzgüter:** Nachvollziehbarkeit von Eingriffen in das System.
2. **Vertrauensgrenzen:** Der Status liegt im Spool des Servers. Ein übernommener Server könnte falsche Ergebnisse eintragen, wie er es mit jedem anderen Eintrag könnte. Bereits vom Zeugen übernommene Einträge kann er nicht ändern.
3. **Angreifer und Fehler:** Volles Auditbuch, laufende Wiederherstellung oder Datenbankfehler sperren die Änderung. Für das Ergebnis bleibt beim Anfragen ein Platz frei.
4. **Rechte und Secrets:** Es gelten die Rechte der Konfigurationsverwaltung. Einträge enthalten keine Secrets. Die Seite zeigt Systemeinträge nur Administratoren.
5. **Datenerhalt:** Die Migration kopiert das Auditbuch vollständig; vorhandene Einträge ändern sich nicht.
6. **Wiederherstellung:** Rettungsarchive aus Schema 4 bis 22 werden angenommen. Dabei fiel auf, dass Archive aus Schema 19 und 20 seit dem Schemawechsel abgelehnt wurden, obwohl es die Migration gab. Das ist behoben und getestet.
7. **Gegenmaßnahmen:** Eintrag vor der Wirkung, feste Kennungen, einmalige Zählung.
8. **Restrisiken:** Fällt der Server länger als 15 Minuten aus, fehlt das Ergebnis im Auditbuch; die Anfrage steht trotzdem darin. Hat der Zeuge einen Eintrag schon übernommen und startet der Server innerhalb der 15 Minuten neu, kann dasselbe Ergebnis doppelt erscheinen.

## Nachweis

- Tests: fremde Rolle, Freitext, doppelte und alte Berichte, volles Auditbuch, Wiederherstellungsbetrieb, Übernahme durch den Zeugen, Seite mit und ohne Eintrag, Migration aus 19 bis 21 und Rettungsarchive aus 4 bis 12 und 19 bis 21.
- Migration: ausdrücklich mit geprüfter Kopie wie bisher. **Der Auditzeuge muss vor dem Server aktualisiert werden**, sonst lehnt er die neuen Aktionen ab und die Übergabe wartet.
- Rückfall: Ältere Server öffnen Schema 22 nicht; dafür dient die Kopie vor der Migration.
