# Diagnosepaket

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt, Baustein der [Systemverwaltung](2026-12-27-system-administration.md).
- Betroffen: REQ-UI-002, REQ-OPS-003; SEC-005, SEC-011, SEC-019; `internal/server`. Issues #33 und #54.
- Für die Fehlersuche an einer fremden Appliance fehlte bisher ein Weg ohne Shell und ohne Bildschirmfotos. Den Befehl `support-summary` gibt es weiter; er arbeitet nur auf einer Kopie des Zustands.

## Optionen und Entscheidung

1. *Protokolle und Konfiguration als Archiv:* enthält Namen, Pfade und womöglich Schlüssel. Verworfen.
2. *Feste Felder und ein bereinigter Protokollauszug (gewählt).*
3. *Direkt an einen Dienst senden:* Es gibt keinen Empfänger, und nichts soll die Appliance von selbst verlassen. Verworfen.

Inhalt, eine JSON-Datei:

| Teil | Felder |
| --- | --- |
| Version | Programmstand, Versionsnummer, Schema |
| System | Startzeit, Last, Arbeitsspeicher, Systempartition |
| Dienste | Zustand der sechs Units von der Seite [Dienste](2026-12-27-services-page.md) |
| Pool | Zustand, Größe und Belegung je Platz, ohne Seriennummern |
| Aufträge | Anzahl je Art und Zustand; die letzten 50 Fehler mit Schritt und Ursache aus der festen Liste |
| Zertifikate | Art und Ablauf |
| Protokoll | Warnungen und Fehler der letzten 7 Tage, höchstens 500 Meldungen, bereinigt |

- Für Namen von Rechnern, Konten, Plänen, Platten und Dateien gibt es kein Feld.
- Freier Text kommt nur aus dem Protokoll. Der Filter ersetzt Schlüssel und Passwörter, Text in Anführungszeichen, Adressen, Pfade, Dateinamen, lange Zeichenketten und alle Namen, die der Appliance bekannt sind. Ein Pfad gilt bis zum nächsten Satzzeichen oder Ende, weil Dateinamen Leerzeichen enthalten können.
- Die Seite zeigt den vollständigen Inhalt vor dem Herunterladen. Heruntergeladen werden genau diese Bytes.
- Das Paket liegt nur im Arbeitsspeicher und höchstens 30 Minuten. Das Herunterladen steht im Auditbuch.

## Sicherheitsbewertung

1. **Schutzgüter:** Namen, Adressen, Dateinamen aus Backups, Schlüssel.
2. **Vertrauensgrenzen:** Browser zu Server mit Sitzung, CSRF und Administratorrecht. Das Protokoll liest weiter nur der eigene Leser `urbackupos-journal`.
3. **Angreifer und Fehler:** Ein Rechner könnte Text in das Protokoll bringen. Er wird gefiltert und als Text angezeigt, nie als HTML.
4. **Rechte und Secrets:** Es gibt kein neues Recht. Der Server liest dafür keine Schlüsseldatei.
5. **Datenerhalt:** nicht betroffen, nur lesend.
6. **Wiederherstellung:** nicht betroffen.
7. **Gegenmaßnahmen:** feste Felder, Filter, Vorschau, kein Versand, Eintrag im Auditbuch.
8. **Restrisiken:** Ein Filter für freien Text ist nie vollständig. Ein Name ohne Pfad, Endung und Anführungszeichen, den die Appliance nicht kennt, bliebe stehen. Dafür gibt es die Vorschau. Die Programme der Appliance schreiben keine Dateinamen aus Backups in das Protokoll.

## Nachweis

- Tests: Filter mit Pfaden, Leerzeichen, Schlüsseln, Adressen und bekannten Namen; Grenze für Meldungen; gleiche Bytes in Vorschau und Datei; fremdes und abgelaufenes Paket; Auditbuch; fremde Rolle.
- Browserprobe: 360 bis 1440 px, vier Farben, hell und dunkel.
- qemu: Paket nach mehreren Backups und Neustarts erstellt, 3,3 KB. Es enthielt weder den Namen des Rechners noch des Kontos, keine Adresse und keinen Schlüssel. Das Protokoll hatte dabei nur zwei Warnungen des Kernels; der Filter für Dateinamen ist deshalb nur durch Tests belegt.
