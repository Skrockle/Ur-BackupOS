# Seiten, die selbst weiterlaufen, und Fortschritt beim Anlegen des Pools

## Kontext und Status

- 30. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Refs #33, #54.
- Auslöser: Nach der Bestätigung „Pool anlegen“ blieb die Seite unverändert offen. Der Helfer meldete nur „läuft“, und sobald die ersten Platten Teil des Pools waren, verschwand auch diese Meldung. Ein Erfolg wurde nie gezeigt.
- Betroffen: `internal/server` (Seite Pool, neue Abfrage), `internal/access` (Sitzungen), `internal/storageprov` und `cmd/urbackupos-pool` (nur Statusmeldung).

## Optionen und Entscheidung

- **Seite neu laden (`meta refresh`):** verworfen. Verliert Eingaben und Fokus und würde die Sitzung verlängern.
- **Dauerverbindung (SSE, WebSocket):** verworfen. Hält Verbindungen offen und braucht eigene Rechteprüfung über die Laufzeit.
- **Gewählt: kleine lesende Abfrage.** `GET /admin/live?view=<Name>` führt denselben Seitencode mit derselben Anmeldung und Rechteprüfung aus und liefert nur den Inhalt ohne Rahmen. Der Browser ersetzt die mit `data-live` benannten Teile. Namen stehen in einer festen Liste, ein Pfad wird nicht angenommen. Abstand 2 Sekunden während der Arbeit, sonst wachsend bis 30 Sekunden, Pause im Hintergrund-Tab. Ohne JavaScript bleibt ein Link „Aktualisieren“.
- **Ablauf:** Absenden (POST), Weiterleitung (303), Seite mit Schritten. Am Ende „Pool ist bereit“ mit dem nächsten Schritt oder der Grund des Fehlers. Danach zeigt die Seite den vorhandenen Pool; „Pool neu aufsetzen“ steht eingeklappt am Ende.
- **Statusdatei des Helfers:** zusätzlich `action`, `started`, `disk`, `disks`. `step` nennt den Schritt, der gerade läuft oder gescheitert ist. Statusdateien früherer Versionen bleiben lesbar. Der Ablauf im Helfer (Prüfungen, Reihenfolge, Abbruch) ist unverändert; `Progress` meldet nur.
- **Kein Stillstand ohne Aussage:** Antwortet der Helfer 90 Sekunden nicht auf eine Anfrage oder steht ein Lauf 30 Minuten ohne neue Meldung, zeigt die Seite einen Fehler. Während eines Laufs wird keine zweite Anfrage angenommen (409).

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Sitzungen, Seriennummern und Poolzustand. Keine Schlüssel in Status oder Antwort.
2. Vertrauensgrenzen: unverändert. Der Browser liest nur, was die Seite selbst zeigt; der Webserver liest weiter nur die Statusdatei des Helfers.
3. Angreifer/Fehler: Eine offene Seite könnte eine Sitzung endlos halten. Deshalb prüft `Sessions.Peek` die Sitzung, ohne Aktivität zu vermerken. Fremde Rolle → 403, unbekannter Name oder weitere Parameter → 404, abgelaufene Sitzung → 401, andere Methoden abgewiesen.
4. Rechte: Die Inhaltsrichtlinie erlaubt zusätzlich `connect-src 'self'`; Verbindungen zu anderen Zielen bleiben gesperrt.
5. Datenerhalt: Keine Änderung an Formatierung, Digest oder Bestätigung.
6. Wiederherstellung: nicht betroffen.
7. Gegenmaßnahmen: Der Browser übernimmt Teile nur aus Antworten desselben Ursprungs, gebaut mit denselben maskierenden Vorlagen.
8. Restrisiken: Bis zu eine Abfrage alle zwei Sekunden je offener Seite während eines Laufs; begrenzt durch die Anmeldung.

## Nachweis und Freigabe

- Tests: Schrittfolge des Helfers, Lauf/Ergebnis/Fehler/Unterbrechung, alte Statusdatei, Rechte der Abfrage, `Peek` ohne Aktivität.
- Browserprobe `tools/browser-pool-check.cjs` mit künstlichem Helfer: Auswahl bis „Pool ist bereit“ ohne Neuladen, 360, 768 und 1440 px, vier Farben, hell und dunkel, axe ohne Befund.
- Offen: Lauf in qemu mit echtem Helfer und acht Platten am Ende des Stapels.
