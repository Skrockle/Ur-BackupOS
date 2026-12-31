# Rechner anbinden mit einem Befehl

## Kontext und Status

- 31. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden; unabhängige Sicherheitsabnahme bleibt Folgegate. Refs #33, #54. REQ-NET-001, SEC-005, SEC-006.
- Auslöser, Justus: „bei agent anbinden ist einfach ein text für das zertifikat. da muss auch ein erzeugen button sein oder ein import“ und „der client ist ja eine software die auch installiert wird und das zertifiakt erzeugen kann“.
- Heute gibt es zwei Seiten: „Agent anbinden“ verlangt ein fertiges Zertifikat als Text, [„Rechner einrichten“](2026-12-27-computer-setup.md) die Ausgabe von `prepare` als Text und danach eine Datei.
- Ergänzt [Agent herunterladen](2026-12-28-agent-download.md) und [Server-CA](2026-12-27-server-ca.md).

## Ablauf

1. **Seite „Rechner anbinden“:** Name, Verzeichnis und Zeitplan eingeben, „Befehl erzeugen“. Alle Menüpunkte und Knöpfe führen hierher.
2. **Befehl auf dem Rechner ausführen**, als der Benutzer, dem die Dateien gehören. Er macht zwei getrennte Schritte:
   - **Installieren:** Archiv von der Appliance laden, Prüfsumme vergleichen, nach `/usr/libexec/urbackupos` auspacken, Dienstdatei ablegen.
   - **Koppeln:** `urbackupos-agent pair` erzeugt die Schlüssel auf dem Rechner, schickt die Anfrage mit dem Code, wartet auf die Einrichtung und richtet sich ein. Danach startet der Dienst.
3. **Die Seite läuft mit:** wartet auf Rechner, Anfrage eingegangen, Speicher wird angelegt, Rettungsbündel herunterladen, eingerichtet, verbunden.

`pair` braucht nur Adresse, Server-CA und Code. Es funktioniert deshalb auch mit einem schon installierten Agenten, später mit einem Installationspaket oder unter Windows.

**Ein Klick bleibt auf der Seite:** das Rettungsbündel herunterladen. Ohne es wäre die Sicherung nach einem Verlust der Appliance nicht zu öffnen. Der Agent wartet so lange und macht danach von selbst weiter.

**Zweiter Weg, ohne direkte Verbindung:** `prepare` schreibt eine Anfragedatei, die Seite nimmt sie als Datei an, danach kommt wie bisher die Einrichtungsdatei. Das Zertifikat als Text für fremde Ziele bleibt nur eingeklappt unter „Erweitert“.

## Code

- 128 Bit Zufall, steht nur im Befehl. Gespeichert wird sein Hashwert. Den Klartext hält der Server nur im Arbeitsspeicher und zeigt ihn nur der Sitzung, die ihn erzeugt hat, solange er gilt. Nach einem Neustart hilft „Neuen Befehl erzeugen“.
- Gilt 30 Minuten und nur für den angelegten Namen. Name, Verzeichnis und Rechte kommen vom Formular, nie vom Rechner.
- Die erste gültige Anfrage verbraucht ihn: Er ist dann fest an die Schlüssel dieses Rechners gebunden. Maßgeblich ist die gespeicherte Einrichtung, die genau einmal geschrieben wird. Vorher fragt der Rechner nach dem Verzeichnis und prüft es, ohne den Code zu verbrauchen; ein Tippfehler legt so nichts an. Derselbe Rechner darf mit demselben Code weitermachen, ein anderer wird abgewiesen, und die Seite meldet das.
- Er handelt im Namen des Administrators, der ihn erzeugt hat. Verliert das Konto seine Rechte oder wird es gesperrt, gilt er nicht mehr. Abmelden schadet nicht. Wer danach auf der Seite fortsetzt oder das Rettungsbündel lädt, steht ab dann dafür ein.

## Prüfung der Appliance

- Der Befehl enthält die Server-CA der Appliance. `curl` vertraut nur ihr und nur für genau diese Adresse. Erst nach dieser Prüfung lädt es etwas herunter; ausgeführt wird nur, was vollständig angekommen ist.
- `curl` liest keine Einstellungen des Benutzers und keine Zertifikate des Systems (`-q`, leeres `--capath`). Die Prüfsumme des Archivs steht im Befehl. Der Code ist nie Argument eines Programms.
- `pair` prüft dieselbe CA noch einmal selbst. Einen Schalter zum Abschalten gibt es nicht.
- Der Weg läuft über den Port der Weboberfläche. Der Agentenport verlangt weiter ausnahmslos ein Clientzertifikat. Hat die Weboberfläche ein eigenes Zertifikat (ACME), bekommt ein Aufruf über die IP-Adresse trotzdem das der Server-CA.

## Abbruch und Wiederholung

| Fall | Verhalten |
|---|---|
| Befehl bricht beim Laden ab | Nichts installiert, derselbe Befehl gilt weiter |
| Rechner geht nach der Anfrage aus | Derselbe Befehl macht mit denselben Schlüsseln weiter, bis zu 24 Stunden. Die erhaltene Einrichtungsdatei liegt privat auf dem Rechner, bis er eingerichtet ist |
| Appliance startet neu, auch bei der Planübernahme | Zustand liegt auf der Platte, der Agent fragt weiter |
| Einrichtung scheitert auf der Appliance | Seite zeigt Grund und „Fortsetzen“, der Agent wartet |
| Code abgelaufen | Beide Seiten sagen es, „Neuen Befehl erzeugen“ mit denselben Angaben |
| Rechner ist schon angebunden | Agent sagt es, startet nur den Dienst und ändert nichts |
| Appliance probt gerade ein Update oder richtet einen anderen Rechner ein | Agent wartet, der Code bleibt frei |

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Zugang neuer Rechner, private Schlüssel des Rechners, Programme mit Leserecht auf dem Rechner.
2. Vertrauensgrenzen: Neu ist ein Weg ohne Anmeldung an der Weboberfläche. Er nimmt nur Code und Anfrage an und gibt nur Zustand und die Einrichtungsdatei des eigenen Rechners zurück.
3. Angreifer/Fehler: Eine falsche Appliance scheitert an der CA. Wer den Befehl mitliest, könnte zuerst koppeln: Die Seite zeigt Prüfsumme und Adresse des Rechners, der echte meldet „Code verbraucht“. Der Fremde bekäme ein leeres Repository unter diesem Namen, keine vorhandenen Daten. Erraten ist bei 128 Bit ausgeschlossen; Anfragen sind in Größe und Zahl begrenzt.
4. Rechte: Erzeugen verlangt das Verwaltungsrecht und steht im Auditbuch, die Annahme ebenso. Der private Schlüssel verlässt den Rechner nie.
5. Datenerhalt: Es wird nichts gelöscht oder überschrieben. Ein nie benutzter Code hinterlässt keine Quelle und keinen Speicher.
6. Wiederherstellung: Das Rettungsbündel bleibt Pflicht vor der ersten Sicherung.
7. Alternativen: Code ohne CA (Vertrauen beim ersten Kontakt) verworfen, weil dann ungeprüfte Programme liefen. Schlüssel in der Appliance erzeugen verworfen. Agentenport ohne Clientzertifikat verworfen, weil er für alle anderen Wege schwächer würde.
8. Restrisiken: Der Code steht im Verlauf der Shell; er ist nach der Kopplung wertlos. Wer die Appliance übernimmt, kann auch falsche Programme ausliefern, wie schon beim Herunterladen.

## Nachweis

- `internal/server/computer_pair_test.go`: vom Befehl bis „verbunden“ mit Neustarts dazwischen, Frist, zweiter Rechner, Rechteentzug, belegter Name, Limit, Warten, abgewiesene Aufrufe, Seite und Datei-Import.
- `cmd/urbackupos-agent/pair_test.go`: Warten und Verbinden, Stromausfall vor dem letzten Schritt, jede Ablehnung mit Grund, falsches Verzeichnis, falsche CA, schon angebunden.
- `tools/browser-connect-check.cjs` mit `TestBrowserConnectLiveFixture`: ganzer Ablauf ohne Neuladen, abgelaufener Befehl, Kopieren, 360 bis 1440 px, hell und dunkel, vier Farben.
- qemu am 31. Dezember (Image aus 178701e, frisches Gerät mit acht Platten, zweiter Linux-Rechner mit SELinux): vom Befehl bis zum ersten abgeschlossenen Backup gut eine Minute, danach Restore abgeschlossen. Derselbe Befehl erneut: „already connected“. Fremde CA: `curl` bricht ab, nichts installiert. Abbruch des Agenten und hartes Ausschalten der Appliance während „Speicher anlegen“: „Fortsetzen“ auf der Seite, der erneut gestartete Befehl wartet und verbindet mit denselben Schlüsseln. Dritter Rechner mit benutztem Code: abgewiesen, Hinweis auf der Seite.
- Dabei gefunden und behoben: Ein abgebrochenes `pair` endete ohne Fehler, der Befehl schaltete dann den Dienst ohne Konfiguration ein. Die Korrektur ist durch einen Test belegt, nicht erneut in qemu.
- Beobachtet: Die Übernahme des neuen Plans startete den Server neu und beendete dabei die Anmeldung. Behoben: [Neustart im selben Prozess](2026-12-27-pool-plan-takeover.md#übernahme).
- Speicherlimit: Vorgeschlagen ist die Hälfte des freien Platzes, auf die erste Stelle abgerundet; der freie Platz steht daneben. Ein höheres Limit gilt erst nach erneutem Absenden desselben Werts. Ohne aktuelle Messung gibt es keinen Vorschlag.
- qemu am 31. Dezember (Image aus 7bc8687, frisches Gerät mit acht Platten, zwei Linux-Rechner): Die offene Seite blieb bei beiden Übernahmen angemeldet, ohne Neuladen. Beim zweiten Rechner lief gerade das Backup des ersten; die Übernahme wartete knapp zwei Minuten auf dessen Ende, danach startete das Backup des zweiten. Beide sind abgeschlossen. Vorschlag 20 GB bei 49,9 GB frei; 999 GB wurde nicht sofort angenommen, der Hinweis erschien und die Eingaben blieben stehen.
- Grenzen: Linux auf x86-64 mit systemd, `curl` und `sudo`. Als root gesicherte Rechner bleiben ausgeschlossen wie bisher.
