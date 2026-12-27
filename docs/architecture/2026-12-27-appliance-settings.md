# Einstellungen, die jede Appliance hat (#33)

## Kontext und Status

- 27. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden.
- REQ-OPS-001, REQ-OPS-002, REQ-SELF-001; SEC-018, SEC-019.
- Problem: Die Ersteinrichtung schrieb auch feste Einträge wie `pool_spool_dir` in die `server.json`. Ein Update tauscht nur den Systemslot. Eine bestehende Appliance hätte die Einträge neuer Seiten nie bekommen.
- Zweites Problem: Die Server-Unit nennt jedes beschreibbare Verzeichnis. Fehlt eines, startet sie nicht. `systemd-tmpfiles-setup` läuft vor dem Einhängen von `/srv/ubos`, legt dort also nichts an. Ein Update mit einem neuen Verzeichnis unter `/srv/ubos` wäre deshalb zurückgefallen.

## Optionen und Entscheidung

1. Nach dem Update die `server.json` ergänzen, vorher kopieren und beim Rückfall zurückspielen. Die alte Version lehnt unbekannte Einträge ab. Schlägt das Zurückspielen fehl oder startet jemand den alten Slot von Hand, startet der Server nicht. Verworfen.
2. Der Server der alten Version überliest unbekannte Einträge. Schwächt die strenge Prüfung und hilft schon ausgelieferten Versionen nicht. Verworfen.
3. **Gewählt:** Die festen Einträge gehören zum Programm. `serve --appliance` ergänzt sie beim Start im Speicher. Die Datei wird dafür nie geschrieben, also braucht es weder Kopie noch Rückweg.

Regeln:

- `applianceSettings` ist die einzige Liste. Die Ersteinrichtung schreibt nur noch, was das einzelne Gerät betrifft.
- Ein Eintrag in der Datei gilt immer, auch ein leerer. Einen fest leeren Eintrag lässt `appliance-address` bei einer neuen Adresse allerdings weg; auf der Appliance setzt niemand einen.
- `--appliance` steht in der Unit und damit im Slot. Der alte Slot startet mit seiner eigenen Unit und derselben Datei wie zuvor. Entwicklungs- und Testserver ohne `--appliance` ändern sich nicht.
- `urbackupos-directories.service` legt die Verzeichnisse unter `/srv/ubos` nach dem Einhängen und vor Update, Ersteinrichtung und Server an. Ein zusätzliches leeres Verzeichnis stört die alte Version nicht.
- Braucht eine neue Version einen Eintrag, der je Gerät verschieden ist, reicht das nicht. Dafür ist eine eigene Entscheidung nötig. Ein Test erzwingt die Einordnung jedes neuen Eintrags.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Startfähigkeit und Einstellungen des Servers. Sicherungen, Schlüssel und Zustand sind nicht betroffen.
2. Vertrauensgrenzen: Die Liste kommt aus dem signierten Slot, nicht aus Browser, Agent oder Datei.
3. Fehler: Abbruch oder Platzmangel beim Update treffen die Datei nicht, weil niemand sie schreibt. Eine beschädigte Datei, doppelte und unbekannte Einträge werden weiter abgelehnt.
4. Rechte und Secrets: Der Server bekommt keine neuen Rechte. Der neue Dienst läuft als root, ohne Netz, und legt nur die Verzeichnisse aus `tmpfiles.d` an, mit denselben Rechten wie im Image. Die Liste enthält keine Secrets.
5. Datenerhalt: Vorhandene Verzeichnisse behalten ihren Inhalt.
6. Wiederherstellung: Eine zurückgespielte Konfiguration bekommt die Einträge der laufenden Version von selbst.
7. Alternativen: siehe Optionen.
8. Restrisiken: Eine neue Version kann eine Seite einschalten, die es vorher nicht gab. Das ist gewollt; die Rechte je Rolle gelten unverändert.

## Nachweis und Freigabe

- Tests: alte Datei bekommt alle fehlenden Einträge, vorhandene, leere und ausgeschaltete bleiben, die Datei bleibt bytegleich, ohne `--appliance` ändert sich nichts, beschädigte Dateien werden abgelehnt. Jeder Eintrag von `server.Config` ist eingeordnet. Jedes Schreibverzeichnis der Server-Unit wird angelegt.
- qemu, 27. Dezember: Eine Appliance aus einem älteren Image wurde über die Seite aktualisiert. Die Seite Konfiguration lief danach ohne Handgriff, die `server.json` blieb unverändert. In einem zweiten Lauf kehrte das Update zurück, und die alte Version lief mit ihrer Datei weiter.
