# Zertifikate ansehen und erneuern

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt, Baustein der [Systemverwaltung](2026-12-27-system-administration.md).
- Betroffen: REQ-UI-002, REQ-OPS-003; SEC-005, SEC-009, SEC-011; `internal/server`, `cmd/urbackupos-server`. Issues #33 und #54.
- Zwei Lücken lagen darunter:
  - Die [Zwischen-CA](2026-12-06-intermediate-ca.md) stellt den Rechnern täglich ihren Zugang aus und gilt ein Jahr. Erneuern konnte sie nur ein Befehl, die Appliance hat aber keine Shell.
  - Mit abgelaufener Zwischen-CA startete der Server nicht mehr. Nach einem Jahr wäre die Oberfläche weg gewesen.

## Optionen und Entscheidung

1. *Wurzelschlüssel auf der Appliance ablegen und alles von selbst erneuern:* hebt die Trennung auf, die den Wurzelschlüssel schützt. Verworfen.
2. *Längere Laufzeit der Zwischen-CA:* verschiebt das Problem. Verworfen.
3. *Erneuern auf der Seite, mit dem Schlüssel vom Papier (gewählt).*

| Zertifikat | Laufzeit | Erneuerung |
| --- | --- | --- |
| Serverzertifikat | zwei Jahre | von selbst beim Start, wenn weniger als 180 Tage bleiben; auf Wunsch über die Seite |
| Webzertifikat (nur mit ACME) | vom Aussteller | von selbst |
| Zertifizierungsstelle der Appliance | zehn Jahre | nein; Browser und Rechner vertrauen ihr. Herunterladen über die Seite |
| Ausstellung für Rechner (Zwischen-CA) | ein Jahr | über die Seite, mit Schlüssel vom Papier und App-Code |
| Zertifizierungsstelle der Rechner (Wurzel) | zehn Jahre | nein |

- Die Zwischen-CA behält ihren Schlüssel und bekommt ein neues Zertifikat. Vorhandene Zugänge der Rechner bleiben gültig.
- Der Server bereitet nur vor: eine Marke oder das neue Zertifikat neben der Konfiguration. Übernommen wird beim nächsten Start durch `appliance-address`. Dieser Schritt bleibt der einzige, der `server.json` schreibt.
- Der Neustart läuft über die Seite [Dienste](2026-12-27-services-page.md), also erst nach laufenden Aufträgen. Wird er abgebrochen, sagt die Seite, dass das neue Zertifikat noch wartet.
- Eine abgelaufene, sonst gültige Zwischen-CA hält den Server nicht mehr auf. Sie stellt nichts mehr aus, aber Anmeldung, Wiederherstellung und Erneuern gehen.
- 30 Tage vor einem Ablauf steht ein offener Punkt auf der Übersicht. Die Benachrichtigungen melden 30 und 7 Tage vorher. Für die Zwischen-CA sind es 60 statt 30 Tage, weil Rechner bis zu 30 Tage aus sein dürfen ([Entscheidung](2026-12-27-agent-certificate-lifetime.md)).
- Ein eigenes Webzertifikat hochzuladen ist nicht enthalten.

## Sicherheitsbewertung

1. **Schutzgüter:** Wurzelschlüssel, Schlüssel der Zwischen-CA, Zugang der Rechner.
2. **Vertrauensgrenzen:** Browser zu Server mit Sitzung, CSRF, Administratorrecht und App-Code. Der Schlüssel vom Papier geht einmal verschlüsselt an den Server.
3. **Angreifer und Fehler:** Ein übernommener Server könnte den Schlüssel vom Papier beim Eingeben mitlesen. Das gilt schon für das Zurückspielen der Konfiguration. Ein falscher oder fremder Schlüssel wird vorher erkannt und ändert nichts. Ein fremdes Zertifikat im Übergabeordner wird beim Start verworfen.
4. **Rechte und Secrets:** Der Schlüssel liegt nur für die Unterschrift in `/run`, also im Arbeitsspeicher, und wird danach entfernt. Der Wurzelschlüssel wird nur im Prozess entschlüsselt. Herunterladen lässt sich nur das öffentliche Zertifikat.
5. **Datenerhalt:** Backups und ihre Schlüssel sind nicht betroffen.
6. **Wiederherstellung:** Ohne den Schlüssel vom Papier lässt sich die Zwischen-CA nicht erneuern; Rechner müssten dann neu angebunden werden. Backups bleiben lesbar.
7. **Gegenmaßnahmen:** Prüfung des Schlüssels, App-Code, Eintrag vor der Wirkung, Prüfung des neuen Zertifikats gegen die Wurzel vor und nach dem Neustart.
8. **Restrisiken:** Ist die Zwischen-CA abgelaufen, sind auch die Zugänge der Rechner abgelaufen. Sie müssen dann neu angebunden werden. Eine früher heruntergeladene Konfiguration enthält das alte Zertifikat; nach dem Zurückspielen muss es erneut erneuert werden.

## Nachweis

- Tests: abgelaufene und fremde Zwischen-CA beim Start, falscher und fremder Schlüssel, erneuerte Zwischen-CA mit demselben Schlüssel, Schlüsseldatei danach weg, zweite Anfrage, Übernahme beim Start, fremdes Zertifikat im Übergabeordner, erneuertes Serverzertifikat mit gleicher Zertifizierungsstelle, fremde Rolle, offener Punkt.
- Browserprobe: 360 bis 1440 px, vier Farben, hell und dunkel.
- qemu: Serverzertifikat erneuert, Zertifizierungsstelle und Fingerabdruck unverändert. Falscher Schlüssel abgelehnt, mit dem richtigen Schlüssel Ausstellung für Rechner erneuert. Ein schon angebundener Rechner sicherte danach ohne Änderung weiter, eine Wiederherstellung ging. Nicht in qemu geprüft: eine schon abgelaufene Zwischen-CA.
