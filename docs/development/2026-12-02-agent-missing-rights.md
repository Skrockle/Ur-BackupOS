# AP05: Native fehlende Quellrechte im Agentenlauf gefencet

2. Dezember 2026, Hermes, Gitea #8. Abnahmebeleg zu Punkt 4 von Issue #8 (fehlende Rechte) auf dem Laborstand `ap05/finish-20261202` vor dem Commit.

## Durchfuehrung

- Neuer nativer Test `TestNativeAgentRunMissingSourceRightsFencesCompletion` (`internal/nativelab/agent_run_test.go`) auf `ur-backupos-dev` (UID 1000, privates Verzeichnis `~/ap05-rights.pVBASw7J`): vollstaendige Agentenkette wie im Abschlussbeleg (verschluesseltes-PKI-mTLS-Watch, gebundener age-Grant, gepinnter Launcher, aufzeichnender Transport, serverseitige Completion-Admission), zusaetzlich eine unlesbare regulaere Datei (Modus 0000) in der synthetischen Quelle. Die Lesbarkeit wurde vor und nach dem Lauf per EACCES-Probe geprueft.
- Binaries am exakten Arbeitsstand: `nativelab.test` ca888fae..., `urbackupos-source-exec` 5b5787f3..., `restic-ubos.1` 0196ad08... (Profildigest), `rest-server-ubos.1` 438a9ce8...; SHA-256 auf der VM zurueckgelesen. Log: `~/ap05-rights.pVBASw7J/native.log`.

## Ergebnis (5,21 s, PASS)

- Der gepinnte Launcher scheiterte an der unlesbaren Datei; der Runner meldete die dauerhafte terminale `failed`/`native_failure`-Beobachtung (Sequenz 2) ueber den aufzeichnenden Transport.
- Die Engine erzeugte trotzdem einen echten Teilsnapshot (1 Punkt mit allen lesbaren Dateien). Die Completion-Enumeration blieb leer, ein manueller `ResolveAgentCompletion` mit erfundenem Erfolg wurde abgelehnt, und der Claim blieb `running` mit ungeaenderter Startfenster- und Ausfuehrungsbindung.
- Kein stale native Lock im Repository; die unlesbare Datei blieb unlesbar.

## Grenzen

- Belegt die Abweisung fehlender Quellrechte nur auf dem Linux-Laborpfad; kein Produkt-Restore, keine Windows-/QNAP-Aussage und keine unabhaengige Sollprovenienz. Der Neustart mitten im Lauf bleibt wie der Produkt-Restore und die dauerhafte atomare Commit-/Recoveryintegration offen.
