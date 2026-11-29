# AP03: Agent-Completion, allgemeine Hostjournale und Supportexporte ohne Klartextmarker

29. November 2026, Gitea #6. Ergaenzt [den S3-/RustFS-Markernachweis](2026-11-29-ap03-s3-marker.md) um die drei bis dahin offenen Teilbereiche des kombinierten Markerpunkts. Basis ist `db893700880ad1202a9170eba5b00e6d6771609e` (main).

Gemeinsame Bausteine (internal/nativelab/marker_scan_test.go): Detektorkontrollen fuer Klartext/Hex/Base64 je Lauf, ein begrenzter Baumscan ueber alle regulaeren Dateien einer Wurzel und ein generalisierter Hostjournalfenster-Scan. Letzterer liest das gesamte Hostjournal eines Zeitfensters (alle Units und Nutzer, soweit vom ausfuehrenden Konto lesbar), begrenzt auf 16 MiB und 8192 Datensaetze, und pollt einen zufaelligen Sentinel auf dem Standardausgabestrom, bis das Journal ihn zurueckgibt: die Journalassimilation ist asynchron, daher wuerde ein einmaliger Scan kurz zuvor eingereichte Datensaetze verfehlen.

## Agent-Completion-Kette

Der bestehende kanonische Lauf `TestNativeAgentRunTiesWatchGrantLauncherAndServerCompletion` (mTLS-Watch, gebundener age-Grant, gepinnter Launcher-Backup, serverseitige unabhaengige Completion-Aufloesung) ist um die Markerpruefungen erweitert: Detektorkontrollen vor dem Lauf, Journalerfassung der transienten Unit waehrend der gesamten Kette, Baumscan der kompletten Fixture (Serverstate, versiegeltes Grant, Agentenbundle, Launcherprofil, Laufzeitjournale, natives Repository) und Hostjournalfenster-Scan des Laufs.

Auf `ur-backupos-dev` (UID 1000) lief die Kette in der transienten Unit `ubos-ap03-native-agent8.service`. Der Standardausgabestrom wird dabei ueber eine private Pipe an `systemd-cat` in dasselbe Journal weitergeleitet: Der Launcher-Supervisor verlangt FD 1 als private Datei (Journald-Sockets werden als `supervisor-roles-fd-1` abgelehnt), direktes `StandardOutput=journal` ist mit dem Launcher inkompatibel. Erforderliche Transfers (Testbinary, `urbackupos-source-exec`, restic-Engine) wurden privat bereitgestellt und per SHA-256 abgeglichen.

- RED: Ein temporaer gepflanzter Journaldatensatz mit dem Klartextmarker (`systemd-cat`) wurde vom Hostjournalfenster-Scan erkannt und liess den Lauf exakt an dieser Pruefung scheitern (Unit agent7).
- GREEN: Unit agent8 bestand: 4 Journaldatensaetze bis Endmarke, Hostjournalfenster sauber (16 Datensaetze, 5 aus der ausfuehrenden Unit), 39 Fixture-Dateien (561.858 Bytes) ohne Klartextmarker.

## Allgemeine Supportexporte

`TestMarkerfreieSupportexporte` (lauf ohne Opt-in, damit CI-versichert): Ein Controllerstate traegt das synthetische Repository-Passwort im Vault. Der Online-Statebackup (`store.Backup`, der `state-backup`-CLI-Pfad) und der Vault-Recovery-Export (`store.ExportVaultRecovery`, der `vault-export`-CLI-Pfad) werden erzeugt und vollstaendig gescannt: 1 Backupdatei (391 KiB SQLite inklusive Vaultciphertext) und 2 Exportdateien (age-Bundle) ohne Klartextmarker; auch Stage-Verzeichnis und Controllerstate selbst bleiben sauber. Die typisierte `support-summary` bleibt durch den bestehenden Nachweis vom 21. November abgedeckt.

## Grenzen

Der Hostjournalfenster-Scan erfasst die Datensaetze, die das ausfuehrende Konto (wheel) lesen kann; root-exklusive Felder oder nicht ueber das Journal gefuehrte Ausgaben sind nicht abgedeckt. Der Nachweis gilt fuer die konkrete transienten Units und das Zeitfenster, nicht fuer beliebige andere Hosts. Die Weiterleitung des Standardausgabestroms ueber `systemd-cat` ist ein Laborhilfsweg fuer den Launcher-Konflikt mit Journal-Sockets, keine Produktkonfiguration. Kein Deployment, keine Betriebs- oder Produktfreigabe.
