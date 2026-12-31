# Agent auf einem Linux-Rechner

Der übliche Weg ist „Rechner anbinden“ in der Weboberfläche: Der Befehl dort installiert den Agenten und verbindet ihn ([Entscheidung](../../docs/architecture/2026-12-31-pair-computer.md)). Ist der Agent schon installiert, reicht der zweite Schritt daraus, mit dem Code und der CA-Datei aus dem Befehl:

```bash
UBOS_PAIR_CODE=CODE /usr/libexec/urbackupos/urbackupos-agent pair --ca ca.pem https://APPLIANCE:9301
```

## Ohne direkte Verbindung

Voraussetzung: `urbackupos-agent`, `urbackupos-source-exec` und `restic` aus demselben Build liegen in `/usr/libexec/urbackupos/`, wie üblich im Besitz von root. „Ohne direkte Verbindung“ auf derselben Seite bietet sie als [ein Archiv](../../docs/architecture/2026-12-28-agent-download.md) mit Prüfsumme an, samt Dienstdatei und den passenden Befehlen. `install` kopiert die beiden letzten geprüft in das Verzeichnis des Agenten. `USER` ist der Benutzer, dem die gesicherten Dateien gehören.

```bash
sudo install -d -m 0700 -o USER /var/lib/urbackupos-agent
/usr/libexec/urbackupos/urbackupos-agent prepare > anfrage.txt   # als USER; Datei in der Weboberfläche importieren
/usr/libexec/urbackupos/urbackupos-agent install DATEI     # als USER; Einrichtungsdatei aus der Weboberfläche
sudo install -m 0644 urbackupos-agent@.service /etc/systemd/system/
sudo systemctl enable --now urbackupos-agent@USER
```

Die Einrichtungsdatei gilt zehn Minuten und nur für diesen Rechner. Die erste Sicherung beginnt gleich nach der Verbindung. Dateien, die `USER` nicht lesen darf, lassen die Sicherung scheitern.
