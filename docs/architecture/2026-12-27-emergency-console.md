# Notfallmenü am Gerät und geschlossene Startzeile

## Kontext und Status

- Datum: 2026-12-27. Verantwortlich: Justus; Umsetzung durch Claude.
- Status: angenommen und umgesetzt, Baustein der [Systemverwaltung](2026-12-27-system-administration.md).
- Betroffen: REQ-OPS-003; SEC-005, SEC-011, SEC-019; `cmd/urbackupos-console`, `cmd/urbackupos-server`, `internal/state`, Helfer für Netz und Firewall, `scripts/image`. Issues #33 und #54.
- Die Appliance hat keine Shell und kein Anmeldekonto. Wer das Passwort verliert oder sich über Netz oder Firewall aussperrt, kam bisher nur mit einer Neuinstallation wieder hinein.

## Optionen und Entscheidung

1. *Root-Anmeldung am Gerät:* zweiter Verwaltungsweg mit vollem Zugriff. Verworfen.
2. *Zurücksetzen ohne Schlüssel:* Zugang zum Gerät genügt dann zur Übernahme. Verworfen.
3. *Festes Menü, Zugang nur mit dem Wiederherstellungsschlüssel (gewählt).*

Ablauf:

- `urbackupos-console` ersetzt die Anmeldeaufforderung auf `tty1` und `ttyS0`. Weitere Textkonsolen öffnen keine Anmeldung.
- Das Menü zeigt Name, Adresse, Fingerabdrücke und ob der Dienst läuft, dazu ob die [Einrichtung im Browser](2026-12-20-appliance-first-start.md) noch offen ist oder die Konfiguration fehlt. Schlüssel und Passwort des ersten Starts stehen dort seit dem 28. Dezember nicht mehr.
- Ohne Schlüssel: Netz auf DHCP, Neustart, Ausschalten, bei mehreren Adressen die Auswahl für die Ersteinrichtung. Wer am Gerät steht, kann auch den Stecker ziehen.
- Mit Schlüssel: Administrator zurücksetzen und Firewall-Grundregel. Das Menü leitet aus der Eingabe den öffentlichen Teil ab und vergleicht ihn mit `/srv/ubos/rescue/recipient.txt`, die nur root ändern kann. Den Schlüssel speichert es nicht und gibt ihn nicht weiter.
- Die Konsole hat US-Belegung. Eine Eingabe mit deutscher Tastatur (Y und Z vertauscht, anderer Bindestrich) erkennt das Menü ebenfalls; die Prüfsumme im Schlüssel verhindert Verwechslungen. Alle Auswahlen sind Ziffern.
- Zum Zurücksetzen hält das Menü den Dienst an und ruft `urbackupos-server administrator-rescue` mit den Rechten des Serverbenutzers auf. Das Konto bekommt ein Einmalpasswort, legt bei der Anmeldung ein eigenes fest und hat danach keinen zweiten Faktor mehr; ihn richtet es im eigenen Konto wieder ein. Sperren und offene Sitzungen enden. Das gilt nur für bestehende Administratoren.
- Netz und Firewall setzen die vorhandenen Helfer mit `reset` zurück. Die alte Einstellung bleibt daneben als `.old` liegen.
- Im Auditbuch steht dafür das Konto `local-admin`.
- GRUB: `superusers` ist gesetzt, aber es gibt kein Kennwort. Startzeile und Befehlszeile lassen sich damit am Gerät nicht mehr öffnen. Beide Slots starten ohne Frage.

„Vorherige Version starten“ kommt mit den Updates in Stufe 2.

## Sicherheitsbewertung

1. **Schutzgüter:** Administratorkonten, Wiederherstellungsschlüssel, Erreichbarkeit.
2. **Vertrauensgrenzen:** Mensch am Gerät zum Menü; Menü zu Helfern über systemd mit festen Unitnamen; Menü zum Serverzustand nur mit den Rechten des Serverbenutzers.
3. **Angreifer und Fehler:** Wer am Gerät steht, kann Sicherungen unterbrechen und das Netz auf DHCP stellen. Zugang zur Verwaltung bekommt er ohne Schlüssel nicht. Der Schlüssel hat 256 Bit, Raten ist aussichtslos; nach einer falschen Eingabe wartet das Menü drei Sekunden.
4. **Rechte und Secrets:** Das Menü hat nur `CAP_DAC_OVERRIDE`, `CAP_SETUID` und `CAP_SETGID` und keinen Zugriff auf Datenpool und LUKS-Schlüssel. Es zeigt keine Texte aus Dateien des Servers ungeprüft an. Schlüssel und Einmalpasswort stehen nicht im Journal; das Menü löscht sie samt Zurückblättern vom Bildschirm.
5. **Datenerhalt:** Keine Funktion löscht Sicherungen, Schlüssel oder Aufträge. Neustart und Ausschalten sind gesperrt, solange ein Root-Helfer arbeitet, zum Beispiel am Datenpool.
6. **Wiederherstellung:** Der Dienst startet auch nach einem fehlgeschlagenen Zurücksetzen wieder.
7. **Gegenmaßnahmen:** feste Auswahl, Rückfrage, Schlüssel je Aktion, Auditbuch.
8. **Restrisiken:**
   - Die Eingabe des Schlüssels ist auf dem Bildschirm sichtbar. Blind sind 74 Zeichen nicht zuverlässig zu tippen. Ein mitgeschnittener serieller Anschluss sieht sie auch.
   - Gegen das Starten von einem USB-Stick und den Ausbau der Platte hilft das Menü nicht. Dafür sind ein Firmwarekennwort und später der verschlüsselte Dienstebereich nötig (SEC-009, offen).
   - Ist der Wiederherstellungsschlüssel verloren, gibt es keinen Weg zurück ins Konto.

## Nachweis

- Tests: offene Aktionen nur mit Bestätigung, fremder und verstümmelter Schlüssel, deutsche Tastatur, laufende Systemaufgabe, fehlgeschlagenes Anhalten und Zurücksetzen, Optionen als Kontoname, fremde Rolle, alte Sitzung, gesperrtes Konto, kaputte Netzeinstellung, Adresswahl.
- qemu mit dem Image aus diesem Stand, Bedienung über die serielle Leitung und den Bildschirm: Hinweis der Ersteinrichtung gelöscht, falscher Schlüssel abgelehnt, Schlüssel mit deutscher Tastatur angenommen, Firewall-Grundregel gesetzt, feste Adresse auf DHCP zurückgesetzt, Administrator zurückgesetzt. Danach gilt das alte Passwort nicht mehr, das neue Konto meldet sich an, und alle drei Änderungen stehen im Auditbuch. Strg-C, Strg-Z und Strg-\ verlassen das Menü nicht. Neustart aus dem Menü führt zu einem neuen Systemstart. Keine SELinux-Ablehnung, keine fehlgeschlagene Unit.
- GRUB in derselben Maschine: „e“ und „c“ fragen nach einem Namen, jede Eingabe endet mit einem Anmeldefehler, danach startet der Slot normal.
- Nicht geprüft: echte Hardware ohne seriellen Anschluss, die Adresswahl bei mehreren Netzkarten im Image (nur im Test) und eine laufende native Sicherung beim Zurücksetzen.
