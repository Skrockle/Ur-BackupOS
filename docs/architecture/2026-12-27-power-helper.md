# Neustart und Ausschalten

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt, Baustein der [Systemverwaltung](2026-12-27-system-administration.md).
- Betroffen: REQ-UI-002, REQ-OPS-003; SEC-005, SEC-011, SEC-019; `internal/hostpower`, `internal/spool`, `cmd/urbackupos-power`, `internal/server`, `internal/state`. Issues #33 und #54.
- Die Appliance hat keine Shell. Ohne diese Seite blieb nur der Netzschalter.

## Optionen und Entscheidung

1. *Sofort neu starten und nur warnen:* bricht laufende Sicherungen ab. Verworfen.
2. *Bei laufenden Aufträgen sperren:* Bei vielen Rechnern gibt es selten eine Lücke. Verworfen.
3. *Aufträge auslaufen lassen (gewählt):* Nach der Rückfrage startet der Server keine neuen Aufträge, führt laufende zu Ende und fragt erst dann den Root-Helfer.

Ablauf:

- Die Seite „Neustart“ zeigt vor der Bestätigung die Folgen und die laufenden Aufträge.
- Die Annahmesperre liegt nur im Speicher und ist von der Sperre für neue Backuppläne getrennt. Abbrechen ist möglich, bis der Helfer beauftragt ist. Nach sechs Stunden Wartezeit gibt der Server auf und startet wieder Aufträge.
- Als laufend zählt ein Auftrag mit gültiger Lease. Eine abgelaufene Lease gehört niemandem mehr und hält den Neustart nicht auf.
- `urbackupos-power` prüft die Anfrage erneut: nur `restart` oder `off`, Konto als Kennung, höchstens eine Minute alt, gleiche Startkennung des Systems. Arbeitet gerade ein anderer Root-Helfer, zum Beispiel am Datenpool, lehnt er ab. Danach ruft er `systemctl --no-block reboot` oder `poweroff` mit festem Pfad auf.
- Lehnt der Helfer ab oder läuft das System nach 90 Sekunden noch, nimmt der Server wieder Aufträge an und nennt den Grund.
- Das Auditbuch enthält Anfrage, Abbruch und Fehlschlag. Den Erfolg trägt der Server nach dem nächsten Start ein, mit der Startzeit des Systems.
- Seit der Seite [Dienste](2026-12-27-services-page.md) kennt der Helfer zusätzlich den Neustart von drei festen Diensten.
- Wartet ein neuer Backupplan auf den Neustart des Dienstes, übernimmt ihn der Systemneustart.

## Sicherheitsbewertung

1. **Schutzgüter:** Verfügbarkeit, laufende Sicherungen, Arbeiten am Datenpool.
2. **Vertrauensgrenzen:** Browser zu Server mit Sitzung, CSRF und Administratorrecht; Server zu Root-Helfer über ein privates Verzeichnis mit einer kleinen Datei.
3. **Angreifer und Fehler:** Ein übernommener Server kann die Appliance neu starten oder ausschalten. Mehr erlaubt der Helfer nicht. Eine liegen gebliebene Anfrage wirkt nach dem Neustart nicht erneut, weil die Startkennung nicht passt; eine Neustartschleife ist so ausgeschlossen.
4. **Rechte und Secrets:** Der Helfer hat kein Netz und keinen Zugriff auf Datenpool und Dienstebereich. Es gibt keine Secrets.
5. **Datenerhalt:** Laufende Aufträge werden zu Ende geführt. Es gibt keinen erzwungenen Neustart in der Oberfläche.
6. **Wiederherstellung:** Nach dem Start gelten dieselben Abläufe wie nach einem Stromausfall.
7. **Gegenmaßnahmen:** Rückfrage, Eintrag vor der Wirkung, erneute Prüfung, Zeitgrenzen.
8. **Restrisiken:** Nach dem Ausschalten geht das Einschalten nur am Gerät. Zwischen der Prüfung des Helfers und dem Herunterfahren kann theoretisch noch ein anderer Helfer starten; systemd beendet ihn dann wie bei jedem Herunterfahren. Startet die Appliance erst nach Ablauf der Berichtsfrist wieder ihren Server, fehlt der Erfolg im Auditbuch.

## Nachweis

- Tests: beide Aktionen mit festen Argumenten, fremde Aktion, altes und vorheriges System, unbekannte Felder, Link statt Datei, arbeitender Helfer, Warten auf Aufträge, Abbruch, abgelaufene Lease, Zeitgrenzen, Ergebnis nach dem Start, fremde Rolle.
- qemu mit dem Image aus diesem Stand, Bedienung nur über die Weboberfläche: Der Neustart führt nach 33 Sekunden zum neuen Systemstart, die Anmeldung geht danach wieder. Ausschalten beendet die Maschine. Nach beiden steht das Ergebnis einmal im Auditbuch. Keine SELinux-Ablehnung, keine fehlgeschlagene Unit.
- Nicht geprüft: echte Hardware und ein Neustart mit laufender nativer Sicherung im Image; das Warten auf Aufträge ist im Servertest belegt.
