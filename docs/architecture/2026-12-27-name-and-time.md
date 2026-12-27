# Name, Zeitzone und Zeitserver der Appliance

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt, Baustein der [Systemverwaltung](2026-12-27-system-administration.md).
- Betroffen: REQ-UI-002, REQ-OPS-003; SEC-005, SEC-011, SEC-019; `internal/hostsetup`, `cmd/urbackupos-host`, `internal/server`, `scripts/image`. Issues #33 und #54.
- Anmeldung (TOTP), Zertifikate, Zeitpläne und Schutzfristen hängen an der Uhr. Bisher war ihr Zustand nicht sichtbar, und ein Netz ohne Zugang zum öffentlichen Zeitdienst ließ sich nicht einrichten.

## Optionen und Entscheidung

1. *Die Uhr im Web stellen:* ein Sprung kann Schutzfristen verkürzen und Zertifikate ungültig machen. Verworfen.
2. *Einstellungen nur in `/etc`:* gehen beim Slotwechsel verloren. Verworfen.
3. *Root-Helfer mit gespeicherter Einstellung (gewählt).*

Ablauf:

- Die Seite „Name und Zeit“ setzt einen Namen (ein DNS-Label), eine Zeitzone aus der Liste des Systems und bis zu vier Zeitserver. Ohne Zeitserver gilt die Vorgabe von Rocky. Server aus DHCP gelten zusätzlich.
- `urbackupos-host` prüft erneut, schreibt die Quelldatei `/etc/chrony.d/ubos.sources` und ruft `hostnamectl`, `timedatectl set-timezone` mit festen Pfaden auf. Die Unit `urbackupos-time-sources` lässt chronyd die Zeitserver neu lesen; als eigener Aufruf, weil SELinux chronyd keine Antwort an den Helfer erlaubt. Danach speichert er `/srv/ubos/system/host.json`. Misslingt ein Schritt, setzt er die vorherige Einstellung.
- Beim Start setzt `urbackupos-host restore` die Einstellung vor chronyd und NetworkManager um. Fehlt die Datei oder ist sie kaputt, gilt die Vorgabe.
- Alle Zeitangaben der Oberfläche folgen der Zeitzone und nennen sie. Gespeichert wird weiter in UTC. Backuppläne behalten ihre eigene Zeitzone.
- Der Server liest den Zustand der Uhr beim Kernel. Ist sie nicht synchron, steht das auf der Übersicht als offener Punkt.
- Das Auditbuch enthält Anfrage und Ergebnis.

## Sicherheitsbewertung

1. **Schutzgüter:** richtige Uhr, Anmeldung, Schutzfristen, Lesbarkeit der Nachweise.
2. **Vertrauensgrenzen:** Browser zu Server mit Sitzung, CSRF und Administratorrecht; Server zu Root-Helfer über ein privates Verzeichnis mit einer kleinen Datei; Zeitserver im Netz.
3. **Angreifer und Fehler:** Ein übernommener Server kann einen fremden Zeitserver eintragen. chrony springt nur bei den ersten drei Messungen nach dem Start und gleicht danach langsam an. Freie Optionen, Pfade oder Zeilen kommen nicht durch die Prüfung.
4. **Rechte und Secrets:** Der Helfer hat kein IP-Netz, kein Recht zum Stellen der Uhr und keinen Zugriff auf Datenpool, Serverzustand und Schlüssel. Es gibt keine Secrets.
5. **Härtung des Servers:** `ProtectClock` sperrt auch das reine Lesen des Zeitzustands. Die Unit entzieht stattdessen `CAP_SYS_TIME` und `CAP_WAKE_ALARM` und behält die Gerätesperre. Ohne diese Rechte lehnt der Kernel jedes Stellen ab.
6. **Datenerhalt:** Es ändert sich nur die Anzeige. Zeitpläne und gespeicherte Zeiten bleiben gleich.
7. **Wiederherstellung:** Die Einstellung überlebt Neustart und Slotwechsel.
8. **Restrisiken:** Zeitserver ohne NTS sind im lokalen Netz fälschbar. Nach einem Neustart mit falschem Zeitserver kann die Uhr springen. NTS und eine Grenze für Sprünge sind nicht enthalten.

## Nachweis

- Tests: Optionen, Pfade und Zeilen in jedem Feld, unbekannte Zonen, fehlgeschlagene Schritte mit Rücknahme, kaputte Datei, fremde Rolle, Anzeige in der gewählten Zone, Zustand der Uhr.
- qemu mit dem Image aus diesem Stand, Bedienung nur über die Weboberfläche: Ohne erreichbaren Zeitserver zeigt die Übersicht die Uhr als offenen Punkt. Nach dem Eintragen eines Zeitservers ist sie in Sekunden synchron. Name, Zeitzone und Zeitserver gelten auch nach einem harten Neustart. Keine SELinux-Ablehnung, keine fehlgeschlagene Unit.
- Nicht geprüft: Slotwechsel im Image und echte Hardware.
