# Systemprotokoll in der Weboberfläche

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt, Baustein der [Systemverwaltung](2026-12-27-system-administration.md).
- Betroffen: REQ-UI-002, REQ-OPS-003; SEC-005, SEC-011, SEC-019; `internal/journalview`, `cmd/urbackupos-journal`, `internal/server`, `scripts/image`. Issues #33 und #54.
- Die Appliance hat keine Shell. Scheitert ein Systemdienst, war der Grund bisher nicht zu sehen, und nach einem Neustart war das Journal weg.

## Optionen und Entscheidung

1. *Serverbenutzer in die Gruppe `systemd-journal`:* Der aus dem Netz erreichbare Dienst könnte dann alles lesen. Verworfen.
2. *Auftragsverzeichnis wie bei den anderen Helfern:* passt für Änderungen, nicht für Lesen. Jede Ansicht schriebe Dateien, und Ausschnitte blieben im Serverzustand liegen. Verworfen.
3. *Kleiner Leser hinter einem lokalen Socket (gewählt).*

Ablauf:

- `/run/urbackupos-journal.sock` gehört dem Serverbenutzer, Modus 0600. systemd startet je Anfrage einen Leser, höchstens vier zugleich und höchstens 20 Sekunden.
- Die Anfrage nennt Dienstgruppe, Schwere, Zeitraum und Position. Der Leser prüft sie gegen die feste Liste in `internal/journalview` und ruft `journalctl` ohne Shell mit festen Feldern auf. Unitnamen, Pfade und freie Suchtexte gibt es nicht.
- Eine Seite hat höchstens 100 Meldungen, eine Meldung höchstens 2000 Bytes. „Ältere Meldungen“ setzt an der letzten gezeigten Meldung an.
- Vorgabe sind Warnungen und Fehler der letzten 24 Stunden aus allen Gruppen: Server, Speicher, Systemdienste, Netzwerk und Kernel.
- Das Journal liegt unter `/srv/ubos/journal` im Dienstebereich und ist als `/var/log/journal` eingehängt. Es übersteht damit Neustart und Slotwechsel. Grenzen: 200 MiB, 90 Tage, 1 GiB freier Platz bleibt.

## Sicherheitsbewertung

1. **Schutzgüter:** Inhalte des Journals, Rechte des Servers, Platz im Dienstebereich.
2. **Vertrauensgrenzen:** Browser zum Server über Sitzung und Administratorrolle; Server zum Leser über den Socket; Text im Journal ist fremde Eingabe.
3. **Angreifer und Fehler:** Ein übernommener Server erreicht nur die feste Dienstliste, keine Anmelde- oder Auditmeldungen des Systems. Meldungen können Steuerzeichen, Auszeichnung oder täuschende Schreibrichtung enthalten: Der Leser ersetzt nicht druckbare Zeichen, die Seite gibt nur Text aus.
4. **Rechte und Secrets:** Der Leser läuft unter einem eigenen flüchtigen Benutzer ohne Capabilities, ohne Netz und ohne Sicht auf `/srv/ubos` und den Datenpool. Lesen darf er durch die Gruppe `systemd-journal`. Einmalpasswort und Wiederherstellungsschlüssel stehen nicht im Journal; Einrichtung und Notfallmenü schreiben sie nur auf die Konsole.
5. **Datenerhalt:** Nur lesen. Die Obergrenze verhindert, dass das Journal den Dienstebereich füllt.
6. **Verfügbarkeit:** Fällt der Leser aus, meldet das nur diese Seite. Fehlt der Dienstebereich, bleibt das Journal im Arbeitsspeicher.
7. **Gegenmaßnahmen:** feste Liste auf beiden Seiten, Mengen- und Zeitgrenzen, Ausgabe nur als Text, Fehlermeldung ohne Einzelheiten.
8. **Restrisiken:** Wer root ist, kann das Journal ändern; es ist kein Nachweis, dafür gibt es das Auditbuch. Das Journal liegt wie der übrige Dienstebereich unverschlüsselt auf der Platte (SEC-009, offen). Das Lesen selbst steht nicht im Auditbuch.

## Nachweis

- Tests: feste Argumente je Dienstgruppe, unbekannte Dienste, Schwere und Positionen, Meldungen als Bytefolge, zu lange Meldungen und Steuerzeichen, volle Seite mit Fortsetzung, nicht lesbares Journal. Seite: Auszeichnung nur als Text, abgelehnte Filter erreichen den Leser nicht, andere Rollen gesperrt, Ausfall des Lesers ohne Einzelheiten.
- qemu mit dem Image aus diesem Stand: alle fünf Gruppen gefiltert, sieben Seiten bis zur ersten Meldung des Kernels geblättert, Antwort nach 0,2 bis 0,6 Sekunden. Nach Ausschalten und neuem Start stehen die Meldungen des vorigen Laufs weiter auf der Seite. Keine SELinux-Ablehnung, keine fehlgeschlagene Unit.
- Nicht geprüft: Erreichen der Obergrenze, voller Dienstebereich und Slotwechsel im Betrieb.
