# Startprüfung und Stromausfall sperren nur den betroffenen Rechner (#33, #17)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Ergänzt den [Routervertrag](2026-10-30-adapter-routing.md) und [Startprüfung liest jedes Repository nur einmal](2026-12-27-startup-inventory-cost.md).
- **Entscheidungen des Projektinhabers vom 27. Dezember 2026:**
  - „Bei zu langer Startprüfung nur den langsamen Rechner sperren?“: „Ja, und erneut prüfen“.
  - „Nach Stromausfall beim Wiederherstellen nur den betroffenen Rechner sperren?“: „Ja, nur den betroffenen“.
- Status: Teil 1 umgesetzt. Teil 2 ist entworfen, noch nicht umgesetzt.
- Betroffen: REQ-JOB-001/003, SEC-011/012; `internal/jobs`, `internal/server`, für Teil 2 `internal/restic`.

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

**Beweis statt Beleg:** Der Startbeleg erhält die Kennung des laufenden Systemstarts (`/proc/sys/kernel/random/boot_id`). Weicht sie beim nächsten Start ab, hat die Maschine neu gestartet, und kein Prozess von damals lebt noch. Eine Uhrzeit wird dafür nicht verwendet.

Nur der betroffene Plan bleibt zu, wenn alles zugleich gilt:

- Der Startbeleg gehört zu dieser Installation, diesem Auftrag, Plan, Versuch und Ziel; der Auftrag ist noch offen und ohne Abschluss.
- Die gespeicherte Startkennung ist gültig und eine andere als die jetzige.
- Im Journal liegt nur die lückenlose Kette bis zum Startbeleg, und die Zielbox ist die reservierte.
- Zwischen Reservierung und Startbeleg: Es gibt keinen Startbeleg, und die reservierte Box ist leer. Vor dem Startbeleg läuft kein schreibender Prozess.
- Die übrige Inventur dieses Plans ist vollständig und ohne Widerspruch.

Alles andere sperrt weiter alle Pläne: dieselbe Startkennung ohne Prozessbeleg (nur der Server ist abgestürzt), alte Startbelege ohne Kennung, ein halb geschriebener Beleg, fremde oder unbekannte Einträge, eine andere Zielbox.

Der Auftrag bleibt „Abgleich erforderlich“, sein Rechner bleibt gesperrt. Er wird weder wiederholt noch als Erfolg gewertet.

### Bestätigung

Heute geht sie nur mit `urbackupos-server restore-abandon` bei gestopptem Server. Die Appliance hat dafür keine Oberfläche.

Ein Knopf im Web braucht vier Teile:

1. „Abbruch bestätigen“ im Auftrag, nur für Administratoren, mit Neuanmeldung und genau dieser Ausführung.
2. Den Beweis, dass nichts mehr schreibt: Der Plan ist gesperrt, und seine Laufzeit hat das Ende oben geprüft. Er ersetzt den gestoppten Server.
3. Dieselbe Reihenfolge wie der Befehl: erst Auftrag schließen und protokollieren, dann Journal und Box beiseitelegen. Nichts wird gelöscht.
4. Den Neustart im Leerlauf, der heute neue Pläne übernimmt. Die Startprüfung öffnet den Plan danach wieder.

Er ist nicht Teil dieser Änderung.

## Verpflichtende Sicherheitsbewertung

1. **Schutzgüter:** Zuordnung fertiger Wiederherstellungen, Sperren offener Aufträge, Sicherungspunkte.
2. **Vertrauensgrenzen:** unverändert. Kein Eingang von Rechnern oder Browsern beeinflusst Zeitgrenze oder Wiederholung.
3. **Angreifer/Fehler:** Ein Rechner mit sehr vielen Punkten kann seine eigene Prüfung verlangsamen, aber nicht mehr die der anderen. Damit Schaden nicht als langsam gilt, zählt nur das Ende der eigenen Zeit.
4. **Rechte und Secrets:** keine neuen. Jede Wiederholung liest die Schlüssel des Plans erneut und schreibt wie bisher Protokolleinträge, höchstens fünfmal je Start.
5. **Datenerhalt:** Die Prüfung liest nur. Ein gesperrter Rechner wird nicht gesichert; das steht in der Oberfläche.
6. **Wiederherstellung:** Formate und Schema bleiben in Teil 1 gleich.
7. **Alternativen:** Alle Pläne gleichzeitig prüfen verworfen, weil die Prüfungen auf kleiner Hardware einander verlangsamen. Unbegrenzt wiederholen verworfen, weil ein Dauerfehler dann nie auffällt.
8. **Restrisiken:** Bis ein später Schaden gefunden wird, haben die anderen Pläne schon gearbeitet. Jeder hat ein eigenes Repository, eine eigene Laufzeit und ein eigenes Ziel. Laufende Sicherungen brechen bei einem solchen Fund ab.

## Nachweis und Freigabe

- `internal/jobs`: langsamer neben schnellem Plan, Öffnen nach bestandener Wiederholung, Ende nach der letzten, Schaden beim Start und in einer Wiederholung, Ausführung ohne Ergebnis, Serverende, altes Verhalten ohne die Option, laufender Auftrag endet trotz späteren Fundes.
- `internal/server`: Status und Texte, Vergabe, Repositoryzugang und Abschlussprüfung des langsamen Plans.
- Offen: Labor mit einem langsamen Plan, Teil 2 mit hartem Ausschalten und zweitem Rechner. Keine Betriebsfreigabe.
