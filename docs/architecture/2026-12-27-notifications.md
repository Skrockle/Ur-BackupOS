# Benachrichtigungen per Mail und Webhook (#33, #54)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden.
- REQ-OPS-001, REQ-OPS-002; SEC-018, SEC-019.
- Problem: Ein fehlgeschlagenes Backup, eine fehlende Platte oder ein voller Speicher stand bisher nur in der Oberfläche. Wer sie nicht öffnet, erfährt nichts davon.

## Optionen und Entscheidung

1. Eigener Dienst mit eigener Warteschlange. Mehr Rechte, mehr Zustand, kein Nutzen bei so wenigen Ereignissen. Verworfen.
2. Ereignisse an den Stellen verschicken, an denen sie entstehen. Ein Neustart oder ein toter Mailserver verliert dann Meldungen, und jede Stelle bräuchte eigene Wiederholungen. Verworfen.
3. **Gewählt:** Der Server prüft jede Minute, was gerade nicht stimmt, und vergleicht es mit dem, was er schon gemeldet hat.

Regeln:

- Acht Ereignisse: Backup fehlgeschlagen, Speicherlimit erreicht (statt „Backup fehlgeschlagen“, einmal je Sicherung), Backup überfällig, Platte fehlt, [Platte auffällig](2026-12-27-disk-health.md), Speicher zu 80 % belegt (noch einmal bei 95 %), Verzeichnis zu 80 % belegt (noch einmal bei 95 %, [Grenzen](2026-12-27-ledger-limits.md)), Zertifikat läuft in 30 Tagen ab (noch einmal bei 7 Tagen).
- Jeder Zustand wird je Weg einmal gemeldet. Neu ist er erst wieder, wenn er sich ändert, zum Beispiel beim nächsten fehlgeschlagenen Auftrag oder bei einer weiteren Platte. Mehrere Meldungen einer Minute kommen in einer Nachricht.
- Als gemeldet gilt nur, was die Gegenseite angenommen hat. Sonst folgen weitere Versuche, erst nach einer Minute, später höchstens stündlich. Solange nichts ankommt, zeigt die Übersicht einen offenen Punkt.
- Lässt sich ein Zustand gerade nicht feststellen, bleibt der bisherige stehen. Unbekannt ist weder Alarm noch Entwarnung.
- Eine fehlende Platte wird erst nach fünf Minuten gemeldet, damit das Öffnen des Pools nach einem Start keinen Alarm auslöst. Ein neuer Plan bekommt 36 Stunden für das erste Backup.
- Der Füllstand kommt aus der Speicherbeobachtung. Gibt es keine, zählt die vollste eingehängte Platte des Pools.
- Mail läuft über STARTTLS oder TLS mit Prüfung des Zertifikats. Ohne Verschlüsselung geht es nur ohne Anmeldung. Webhooks gehen nur an `https://`, ohne Umleitungen, als JSON.
- Die Nachricht ist in der Sprache, in der zuletzt gespeichert wurde.

Dateien im Verzeichnis `notify` des Servers: `settings.json` (Einstellungen) und `state.json` (schon gemeldet). Nur die Einstellungen gehören zur Sicherung der Konfiguration. Geht `state.json` verloren, kommt eine Meldung doppelt, aber keine fällt weg.

Das Schema der Datenbank ändert sich nicht. Eine ältere Version lässt das Verzeichnis liegen und verschickt nichts.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Mailpasswort und Webhook-Adresse, dazu Namen von Rechnern und Plänen in den Nachrichten. Backups und ihre Schlüssel sind nicht betroffen.
2. Vertrauensgrenzen: Der Server baut erstmals selbst Verbindungen zu frei eingetragenen Zielen auf. Mail- und Webhook-Anbieter lesen die Nachrichten mit.
3. Angreifer und Fehler: Eine Administratorsitzung könnte den Server als Sprungbrett ins eigene Gerät nutzen. Eigene, Loopback- und Link-Local-Adressen sind deshalb nach der Namensauflösung gesperrt. Adressen im lokalen Netz sind erlaubt, denn dort stehen Mailserver oft. Antworten der Gegenseite erscheinen nie auf der Seite, nur eine feste Ursache.
4. Rechte und Secrets: Nur Administratoren, mit Formularschutz und Nachweis. Passwort und Webhook-Adresse sind mit age an den Tresorschlüssel versiegelt und an Server, Port und Benutzer gebunden. Wer nur die Datei ändert, kann das Passwort nicht an einen anderen Server schicken lassen. Eine Änderung dieser drei Angaben verlangt das Passwort neu. Angezeigt wird keines von beiden, vom Webhook nur der Servername.
5. Datenerhalt: Die Prüfung liest nur. Ein Fehler beim Versand hält weder Backup noch Konsole auf. In der Wiederherstellungsansicht ruht sie.
6. Wiederherstellung: Die Einstellungen liegen in der Sicherungsdatei und brauchen den Tresorschlüssel, der ebenfalls darin liegt.
7. Alternativen: Unverschlüsselte Webhooks und abschaltbare Zertifikatsprüfung sind verworfen, weil die Adresse selbst das Geheimnis ist.
8. Restrisiken: Fällt die Appliance oder ihr Netz ganz aus, kommt keine Nachricht. Das kann nur ein Wächter außerhalb melden. Nachrichten nennen Rechner und Pläne gegenüber dem Anbieter.

## Vertrauensspeicher des Images

Das Image enthielt keine Zertifizierungsstellen: `/etc/pki/ca-trust/extracted` entsteht erst durch `update-ca-trust`, und die Paketskripte laufen beim Bau nicht. Keine ausgehende TLS-Verbindung wäre zustande gekommen, auch nicht für ein Webzertifikat über ACME. `build-image.sh` erzeugt den Speicher jetzt und bricht ohne ihn ab.

## Nachweis und Freigabe

- Tests mit örtlichem Mail- und Webhook-Empfänger: jedes Ereignis genau einmal, Unbekannt, Wartezeiten, Wiederholung, abgeschaltete Regel, verlorener Zustand, versiegelte und verschobene Geheimnisse, Rollen, Formularschutz, ungültige Angaben, falsches Passwort, nicht vertrautes Zertifikat, Umleitung und gesperrte Adressen.
- Browserprobe der Seite in allen Breiten und Farben.
- Lauf des Appliance-Images in qemu mit einem Testempfänger für Mail und Webhook: Ein falsches Passwort wurde mit verständlicher Meldung abgelehnt, ebenso die eigene Adresse als Webhook-Ziel. Die Testnachricht kam auf beiden Wegen an. Nach einem Start ohne eine der acht Datenplatten kam nach gut sechs Minuten „Eine Platte fehlt, Platz s3“ einmal per Mail und einmal per Webhook an. Das Image enthielt dafür nachträglich die Test-CA des Empfängers.
- An echte Empfänger ist nichts verschickt worden.
- Nicht enthalten: „Anmeldung gesperrt“, „Update verfügbar“, Wochenbericht, eigene Zertifizierungsstelle für den Mailserver.
