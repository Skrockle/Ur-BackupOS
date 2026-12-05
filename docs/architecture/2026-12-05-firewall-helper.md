
## Webseite und Übergabe

`/admin/setup/firewall` (nur Administratoren, Konfiguration `firewall_spool_dir`, Verzeichnis 0700 und im Besitz des Serverbenutzers, sonst Startabbruch). Die Seite validiert und berechnet den Plan selbst, legt `request.json` atomar ab und liest `status.json`. Die systemd-Pfadeinheit `deploy/appliance/systemd/urbackupos-firewall.path` startet den Helfer als Root (`ReadWritePaths` nur das Spool-Verzeichnis). Der Helfer prüft erneut und ruft nur `/usr/bin/firewall-cmd`. Der Test läuft 120 s; „Dauerhaft übernehmen“ schreibt die Bestätigung. Das Spool-Verzeichnis gehört dem Serverbenutzer, die Statusdatei dem Helfer.
