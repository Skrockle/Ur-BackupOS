# Seiten, die selbst weiterlaufen, und Fortschritt beim Anlegen des Pools

## Kontext und Status

- 30. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Refs #33, #54.
- Auslöser: Nach der Bestätigung „Pool anlegen“ blieb die Seite unverändert offen. Der Helfer meldete nur „läuft“, und sobald die ersten Platten Teil des Pools waren, verschwand auch diese Meldung. Ein Erfolg wurde nie gezeigt.
- Betroffen: `internal/server` (Seite Pool, neue Abfrage), `internal/access` (Sitzungen), `internal/storageprov` und `cmd/urbackupos-pool` (nur Statusmeldung).

## Optionen und Entscheidung

- **Seite neu laden (`meta refresh`):** verworfen. Verliert Eingaben und Fokus und würde die Sitzung verlängern.
- **Dauerverbindung (SSE, WebSocket):** verworfen. Hält Verbindungen offen und braucht eigene Rechteprüfung über die Laufzeit.
- **Gewählt: Die Seite fragt sich selbst ab.** Der Browser ruft die eigene Adresse der Seite mit der Kopfzeile `X-Ubos-Live: 1` erneut auf. Es läuft derselbe Seitencode mit derselben Anmeldung und Rechteprüfung. Ersetzt werden nur die mit `data-live` benannten Teile, die sich geändert haben. Eine Seite nutzt das, indem sie ihre Zustandsbereiche so benennt; eigene Abfragen oder eigenes JavaScript braucht sie nicht.
- **Regeln im Browser:** 2 Sekunden Abstand, solange etwas mit `data-live-busy` läuft oder sich ändert, sonst wachsend bis 30 Sekunden, Pause im Hintergrund-Tab. Teile mit begonnener Eingabe, Fokus in einem Feld oder markiertem Text bleiben unverändert; aufgeklappte Teile, Scrollstelle und Fokus bleiben erhalten. Vorgelesen wird nur ein neuer Zustand (`data-live-text`). Bricht die Verbindung ab, steht das nach dem zweiten Versuch auf der Seite, und es wird weiter versucht. Ist danach die Sitzung weg, führt die Seite zur Anmeldung. Ohne JavaScript bleibt ein Link „Aktualisieren“.
- **Reine Zustandsseiten (31. Dezember):** Übersicht, Rechner, Rechnerdetail, Speicher, Aufträge, Pläne, Jobpools, Systemleistung, Dienste, Zertifikate und Neustart laden ihren ganzen Inhalt nach (`LiveWhole`), samt Kopfbereich. Seiten mit Formularen (Rechner anbinden, Konfiguration, Netzwerk, Name und Zeit) benennen nur ihre Zustandsbereiche; Formulare werden nie ersetzt. Läuft ein Vorgang, wird häufiger gefragt. Ein Teil, dessen Absenden noch läuft (`data-busy`), bleibt stehen.
- **Ablauf:** Absenden (POST), Weiterleitung (303), Seite mit Schritten. Am Ende „Pool ist bereit“ mit dem nächsten Schritt oder der Grund des Fehlers. Danach zeigt die Seite den vorhandenen Pool; „Pool neu aufsetzen“ steht eingeklappt am Ende.
- **Nach jedem Absenden (31. Dezember):** Firewall, Name und Zeit, Konfiguration und die Bestätigung im Netzwerk leiten auf ihre Seite weiter (303). Offen ist eine Anfrage, solange `request.json` neuer ist als `status.json` (`handoffStage`); das gilt auch nach Neuladen und Neustart, ohne weiteren Merker. Bis zur Antwort steht dort „Wird übernommen“ und das Formular zeigt die gesendeten Angaben, danach zehn Minuten lang „Übernommen“ mit Zeit oder der Fehler. Nach einer Minute ohne Antwort (Netzwerk: zwei) steht „Der Helfer antwortet nicht“. Laufende Änderungen stehen unter Vorgänge.
- **Schritte, die den Server oder seine Adresse wegnehmen** (Neustart, Dienste, Konfiguration zurückspielen, Adresse ändern oder zurücknehmen): keine Weiterleitung, sie würde ins Leere führen. Die Antwort auf das Formular fragt selbst weiter (`follow`), und das Skript setzt die Adresse der Seite ein, damit Neuladen nichts erneut absendet.
- **Meldungen über dem Inhalt** sind ein eigener Bereich: Ein Fehler, der erst während der Arbeit entsteht, erscheint auf der offenen Seite. Eine Meldung, mit der die Seite kam, bleibt stehen.
- **Bereit heißt: Der Speicher antwortet (31. Dezember).** systemd meldet RustFS als gestartet, während es noch bis zu 14 Sekunden mit 503 antwortet. Letzter Schritt ist deshalb „Auf den Speicher warten“: Der Helfer fragt ohne Zugangsdaten und mit geprüftem Zertifikat, bis eine Antwort unter 500 kommt, höchstens zwei Minuten. Danach steht dort „Der Pool ist eingerichtet, aber der Speicher antwortet nicht“. Das Rettungsbündel entsteht vorher und hängt nicht davon ab.
- **Statusdatei des Helfers:** zusätzlich `action`, `started`, `disk`, `disks`. `step` nennt den Schritt, der gerade läuft oder gescheitert ist. Statusdateien früherer Versionen bleiben lesbar. Der Ablauf im Helfer (Prüfungen, Reihenfolge, Abbruch) ist unverändert; `Progress` meldet nur.
- **Kein Stillstand ohne Aussage:** Antwortet der Helfer 90 Sekunden nicht auf eine Anfrage oder steht ein Lauf 30 Minuten ohne neue Meldung, zeigt die Seite einen Fehler. Während eines Laufs wird keine zweite Anfrage angenommen (409).

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Sitzungen, Seriennummern und Poolzustand. Keine Schlüssel in Status oder Antwort.
2. Vertrauensgrenzen: unverändert. Der Browser liest nur, was die Seite selbst zeigt; der Webserver liest weiter nur die Statusdatei des Helfers.
3. Angreifer/Fehler: Eine offene Seite könnte eine Sitzung endlos halten. Deshalb prüft `Sessions.Peek` die Sitzung, ohne Aktivität zu vermerken. Fremde Rolle → 403, abgelaufene Sitzung → 401. Die Kopfzeile wirkt nur bei GET und kann höchstens die eigene Sitzung früher enden lassen.
4. Rechte: Bisher verbot die Inhaltsrichtlinie jede Abfrage durch Skripte. Ohne `connect-src 'self'` ist kein Nachladen möglich; erlaubt ist damit nur die eigene Appliance. Skripte aus der Seite selbst oder von anderen Zielen bleiben gesperrt.
5. Datenerhalt: Keine Änderung an Formatierung, Digest oder Bestätigung.
6. Wiederherstellung: nicht betroffen.
7. Gegenmaßnahmen: Der Browser übernimmt Teile nur aus Antworten desselben Ursprungs, gebaut mit denselben maskierenden Vorlagen.
8. Restrisiken: Bis zu eine Abfrage alle zwei Sekunden je offener Seite während eines Laufs; begrenzt durch die Anmeldung.

## Nachweis und Freigabe

- Tests: Schrittfolge des Helfers, Lauf/Ergebnis/Fehler/Unterbrechung, alte Statusdatei, Rechte der Abfrage, `Peek` ohne Aktivität.
- Browserprobe `tools/browser-pool-check.cjs` mit künstlichem Helfer: Auswahl bis „Pool ist bereit“ ohne Neuladen, 360, 768 und 1440 px, vier Farben, hell und dunkel, axe ohne Befund.
- Nächteprobe `tools/browser-nights-check.cjs`: Übersicht und Rechner folgen von selbst; offene Suche, markierter Text und Fokus bleiben.
- Rückmeldung `tools/browser-feedback-check.cjs`: übernommen, abgelehnt und gescheitert kommen ohne Neuladen an; Eingaben bleiben. Dazu Tests für `handoffStage`, Firewall, Name und Zeit, Netzwerk, Dienste und Neustart. Netzwerk und Neustart sind nur mit künstlichem Helfer geprüft.
- Offen: Lauf in qemu mit echtem Helfer und acht Platten am Ende des Stapels.
