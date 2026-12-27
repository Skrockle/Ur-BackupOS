

> Ersetzt am 27. Dezember 2026 durch die [Firewall auf nftables](2026-12-27-firewall-nftables.md). Der Text beschreibt den alten Stand.
## Webseite und Übergabe

`/admin/setup/firewall` (nur Administratoren, Konfiguration `firewall_spool_dir`, Verzeichnis 0700 und im Besitz des Serverbenutzers, sonst Startabbruch). Die Seite validiert und berechnet den Plan selbst, legt `request.json` atomar ab und liest `status.json`. Die systemd-Pfadeinheit `deploy/appliance/systemd/urbackupos-firewall.path` startet den Helfer als Root (`ReadWritePaths` nur das Spool-Verzeichnis). Der Helfer prüft erneut und ruft nur `/usr/bin/firewall-cmd`. Der Test läuft 120 s; „Dauerhaft übernehmen“ schreibt die Bestätigung. Das Spool-Verzeichnis gehört dem Serverbenutzer, die Statusdatei dem Helfer.

## Härtung (nach Prüfung auf der Testinstanz)

- Der Helfer legt Dateien im Spool-Verzeichnis nur exklusiv unter zufälligem Namen ohne Symlink-Folgen an und ersetzt das Ziel per `rename`; Lesen mit `O_NOFOLLOW|O_NONBLOCK`, nur reguläre Dateien bis 4 KiB.
- „Bestätigen“ vertraut nicht der Statusdatei im Spool-Verzeichnis, sondern einem Testeintrag in `/run/urbackupos-firewall` (nur Root). Ohne laufenden Test desselben Plans wird abgelehnt. Der Helfer nimmt nur den als letztes Argument übergebenen Konsolen-Port an.
- Aussperrschutz: Die Seite lässt „Bestätigen“ nur zu, wenn die Anfrage aus einem der neuen Netze kommt (`clientInPolicy`). So lässt sich ein falsches Netz nicht über den alten Zugang dauerhaft machen.

## Fehler beim Übernehmen (behoben)

Beim ersten echten Test blieb die Laufzeitregel nach „Dauerhaft übernehmen“ auf ihrem 120-s-Timer: firewalld meldet beim erneuten Hinzufügen `ALREADY_ENABLED` und behält den Timer, die alte Regel war entfernt, der Port schloss sich. Jetzt entfernt `Confirm` die Laufzeitregel und setzt sie ohne Timer neu; `Apply` lässt bereits dauerhafte Regeln unberührt und meldet den Zustand sofort als bestätigt (kein neuer Test über einer bestätigten Regel). Die Tests nutzen eine Attrappe, die firewalld nachbildet (Timer, `ALREADY_ENABLED`, getrennte Laufzeit- und dauerhafte Regeln).
