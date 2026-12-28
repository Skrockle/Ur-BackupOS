# Startprüfung und Stromausfall sperren nur den betroffenen Rechner (#33, #17)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Ergänzt den [Routervertrag](2026-10-30-adapter-routing.md) und [Startprüfung liest jedes Repository nur einmal](2026-12-27-startup-inventory-cost.md).
- **Entscheidungen des Projektinhabers vom 27. Dezember 2026:**
  - „Bei zu langer Startprüfung nur den langsamen Rechner sperren?“: „Ja, und erneut prüfen“.
  - „Nach Stromausfall beim Wiederherstellen nur den betroffenen Rechner sperren?“: „Ja, nur den betroffenen“.
- Status: beide Teile umgesetzt und im Labor geprüft.
- Betroffen: REQ-JOB-001/003, SEC-011/012; `internal/jobs`, `internal/server`, für Teil 2 `internal/restic` und `internal/restoretarget`.

## Teil 1: Zeitgrenze je Plan

Bisher hatten alle Pläne zusammen fünf Minuten. Lief die Zeit ab, bekam bis zum nächsten Start kein Rechner mehr einen Auftrag.

1. **Erste Prüfung:** Die fünf Minuten teilen sich die Pläne. Jeder bekommt den gleichen Anteil an der noch übrigen Zeit; was ein schneller Plan nicht braucht, fällt den nächsten zu. Ein Zehntel bleibt zurück, damit der letzte Plan vor der gemeinsamen Grenze endet.
2. **Zu langsam:** Endet genau die eigene Zeit, bleibt nur dieser Plan zu. Die anderen beginnen.
3. **Wiederholung:** nach 1, 5, 15, 30 und 60 Minuten Pause, jeweils die ganze Prüfung mit bis zu fünf Minuten. Besteht sie, öffnet der Plan ohne Neustart.
4. **Ende:** Nach der sechsten Prüfung bleibt der Plan bis zum nächsten Start gesperrt. Oberfläche und Übersicht nennen den Grund.
5. **Nichts läuft daneben:** Solange die Prüfung aussteht, bekommt der Rechner kein Angebot, keinen Schlüssel und keinen Zugang zum Repository. Auch Abschlussprüfung und Abgleich seiner Sicherungen warten.

**Wiederholt wird nur das Zeitende.** Schaden, Widerspruch und jeder andere Fehler sperren beim Start weiter alle Pläne. Findet erst eine Wiederholung den Schaden, startet nichts Neues mehr und jeder Repositoryzugang schließt. Eine laufende Wiederherstellung eines anderen Plans darf enden, damit ihr Ergebnis nicht verloren geht. Danach beendet sich der Server; der nächste Start findet den Schaden erneut und sperrt alles.

Fällt ein Fehler mit dem Zeitende zusammen, zählt er als Zeitende. Das ist sicher: Ohne vollständige Prüfung öffnet nichts, und die Wiederholung findet ihn wieder.

Das gilt nur für Planbündel der Appliance. Handgeschriebene `local_jobs` behalten die einmalige Prüfung.

## Teil 2: Stromausfall mitten in einer Wiederherstellung

Fällt der Strom aus, fehlt der Beleg, dass der Prozess geendet hat. Bisher sperrt das alle Pläne, bis jemand `restore-abandon` ausführt.

**Beweis statt Beleg:** Die Reservierung der Zielbox erhält die Kennung des laufenden Systemstarts (`/proc/sys/kernel/random/boot_id`). Sie entsteht vor dem Prozess, im selben Serverlauf wie der Startbeleg, und deckt deshalb beide ab. Weicht sie beim nächsten Start ab, hat die Maschine neu gestartet, und kein Prozess von damals lebt noch. Eine Uhrzeit wird dafür nicht verwendet.

Nur der betroffene Plan bleibt zu, wenn alles zugleich gilt:

- Reservierung und Startbeleg gehören zu dieser Installation, diesem Auftrag, Plan, Versuch und Ziel; der Auftrag ist noch offen und ohne Abschluss.
- Die gespeicherte Startkennung ist gültig und eine andere als die jetzige.
- Im Journal liegt nur die lückenlose Kette bis zum Startbeleg, und die Zielbox ist die reservierte.
- Fiel der Strom schon vor dem Startbeleg aus, gibt es keinen Startbeleg, und die reservierte Box ist leer. Vor dem Startbeleg läuft kein schreibender Prozess.
- Die übrige Inventur dieses Plans ist vollständig und ohne Widerspruch.

Alles andere sperrt weiter alle Pläne: dieselbe Startkennung ohne Prozessbeleg (nur der Server ist abgestürzt; Ausnahme: [nie gestartet](2026-12-28-restore-never-started.md)), alte Reservierungen ohne Kennung, ein halb geschriebener Beleg, fremde oder unbekannte Einträge, eine andere Zielbox.

Liefert das System keine Kennung, bleibt es beim alten Verhalten.

**Format:** Reservierungen mit Kennung haben Format 2. Alte lesen sich unverändert. Eine Version ohne diese Änderung lehnt Format 2 ab und sperrt dann alle Aufträge, wenn nach dem Update schon eine Wiederherstellung lief. Vor einer Rückkehr zur alten Version also keine Wiederherstellung starten.

Der Auftrag bleibt „Abgleich erforderlich“, sein Rechner bleibt gesperrt. Er wird weder wiederholt noch als Erfolg gewertet.

### Bestätigung

Im Web über den Knopf im Auftrag, bei gestopptem Server mit `urbackupos-server restore-abandon`. Entscheidung: [Abgebrochene Wiederherstellung im Web bestätigen](2026-12-27-restore-abandon-button.md).

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Zuordnung fertiger Wiederherstellungen, Sperren offener Aufträge, Sicherungspunkte.
2. **Vertrauensgrenzen:** unverändert. Kein Eingang von Rechnern oder Browsern beeinflusst Zeitgrenze oder Wiederholung.
3. **Angreifer/Fehler:** Ein Rechner mit sehr vielen Punkten kann seine eigene Prüfung verlangsamen, aber nicht mehr die der anderen. Damit Schaden nicht als langsam gilt, zählt nur das Ende der eigenen Zeit.
4. **Rechte und Secrets:** keine neuen. Jede Wiederholung liest die Schlüssel des Plans erneut und schreibt wie bisher Protokolleinträge, höchstens fünfmal je Start.
5. **Datenerhalt:** Die Prüfung liest nur. Ein gesperrter Rechner wird nicht gesichert; das steht in der Oberfläche.
6. **Wiederherstellung:** Das Schema bleibt gleich. Teil 1 ändert kein Format, Teil 2 die Reservierung (Format 2, siehe oben).
7. **Alternativen:** Alle Pläne gleichzeitig prüfen verworfen, weil die Prüfungen auf kleiner Hardware einander verlangsamen. Unbegrenzt wiederholen verworfen, weil ein Dauerfehler dann nie auffällt.
8. **Restrisiken:** Bis ein später Schaden gefunden wird, haben die anderen Pläne schon gearbeitet. Jeder hat ein eigenes Repository, eine eigene Laufzeit und ein eigenes Ziel. Laufende Sicherungen brechen bei einem solchen Fund ab.

## Nachweis und Freigabe

- `internal/jobs`: langsamer neben schnellem Plan, Öffnen nach bestandener Wiederholung, Ende nach der letzten, Schaden beim Start und in einer Wiederholung, Ausführung ohne Ergebnis, Serverende, altes Verhalten ohne die Option, laufender Auftrag endet trotz späteren Fundes.
- `internal/server`: Status und Texte, Vergabe, Repositoryzugang und Abschlussprüfung des langsamen Plans.
- `internal/restoretarget`, `internal/restic`: Startkennung gleich, fehlend, fehlerhaft und verändert, alte Reservierung, halb geschriebene und fremde Einträge, fehlende oder ersetzte Zielbox, anderer Auftrag oder Versuch.
- `internal/nativelab` mit restic 0.20.0: Neustart der Maschine sperrt nur den Plan, Serverabsturz sperrt alles, Abbruch vor dem Prozessstart sperrt nur den Plan. Die andere Startkennung ist dort in den Beleg geschrieben, die Maschine startet nicht neu.
- Labor am 28. Dezember 2026 (QEMU-Appliance mit RustFS, zwei Rechner, synthetische Daten):
  - VM bei 102 von 300 MB hart ausgeschaltet. Danach blieb nur der betroffene Plan gesperrt; ein neuer Auftrag des anderen lief durch. Nach der Bestätigung im Web gelangen dort wieder Sicherung und Wiederherstellung. Zweiter Durchgang mit vertauschten Rechnern: gleiches Ergebnis, der andere sicherte während der Sperre neu.
  - Serverende ohne Neustart der Maschine: alle Pläne gesperrt. Nach dem Neustart nur noch der betroffene.
  - Engine eines Plans angehalten: Der andere arbeitete nach zweieinhalb Minuten, der langsame blieb gesperrt. Nach dem Lösen öffnete ihn die erste Wiederholung ohne Neustart des Servers.
  - Offen: Ein Start sperrte einmal alle Pläne, ohne dass ein offener Auftrag oder Schaden zu finden war. Ein Neustart des Dienstes genügte. Laut Protokollen fiel die Entscheidung höchstens neun Sekunden nach dem Öffnen der Pläne und bevor eine Engine des ersten Plans zu sehen war; ein bleibender Schaden scheidet damit aus. Vermutet wird die feste Grenze von fünf Sekunden je Datenbankzugriff auf dem stark belasteten Laborgerät. Neun Nachstellversuche, fünf davon mit gedrosselter CPU, blieben ohne Befund. Seitdem nennt das Serverprotokoll den Grund, auch wenn kein Plan beteiligt ist.
- Keine Betriebsfreigabe.
