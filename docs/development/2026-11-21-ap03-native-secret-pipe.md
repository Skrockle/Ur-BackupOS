# AP03: Native Passwortübergabe im isolierten Restore-Test

21. November 2026, [AP03/#6](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/6), SEC-008, REQ-OPS-003.

Der opt-in-Test `TestNativeAgentGrantVaultDispatchRecipientAndPasswordPipe` prüft die empfängergebundene Vault-Freigabe bis zum echten Source-Launcher und gepinnten restic. Der Launcher erhält das synthetische Passwort über einen Dateideskriptor; sein Argument- und Umgebungsvektor sowie erfasstes stdout/stderr werden auf den Passwortmarker geprüft. Bei Fehlern wird der Marker selbst nicht ausgegeben. Ein Backup und ein isolierter Restore mit Inhaltsvergleich sowie `restic check --read-data` belegen die funktionierende Übergabe. Der Controllerclaim bleibt `running`; der Test erzeugt keinen Jobcommit.

Bestanden: ein expliziter nativer Lauf lokal (5,57 s) und ein Lauf auf `ur-backupos-dev` als UID 1000 (5,87 s); Engine, Launcher und Testbinary vor Ausführung per SHA-256 abgeglichen. Nur ein neu angelegtes privates Verzeichnis im Benutzer-Home, kein Zugriff auf den AP03-Dienstzustand, keine Änderung am laufenden Dienst. `go test ./...`, `go vet ./...`, `make fmt-check` und `git diff --check` bestanden.

**Grenze:** Erfasst sind die Launcher-Argumente/-Umgebung und die vom Launcher erfassten Prozessausgaben dieser Teststrecke. Der Nachweis deckt weder beliebige Hostjournale noch einen allgemeinen Supportexport ab.
