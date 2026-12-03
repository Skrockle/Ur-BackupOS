# AP05: Native Agenten-Neustart nach Prozess-Tod mitten im Lauf

2. Dezember 2026, Hermes, Gitea #8. Abnahmebeleg zu Punkt 4 von Issue #8 (Neustart) auf dem Arbeitsstand vor dem Commit.

## Durchfuehrung

- Neuer nativer Test `TestNativeAgentRunRestartsAfterAgentDeathMidRun` mit Opfer-Subprozess `TestNativeAgentRunMidRunVictim` (`internal/nativelab/agent_restart_test.go`), gelaufen auf `ur-backupos-dev` (UID 1000, privates Verzeichnis `~/ap05-restart.04kr2YC6`): Der Opfer-Agentenfprozess fuehrt die volle Kette (mTLS-Watch, gebundener age-Grant, gepinnter Launcher) aus; das Elternteil toetet ihn per SIGKILL sofort nach der ersten `scanning`-Meldung mitten im Backup.
- Der Test-Controller (`agentRunController`) dient jetzt wie der Produktionscontroller die Offers und Statusberichte dynamisch aus dem Store aus (statt einer statischen Offer); alle drei bestehenden Agenten-Lauftests bestanden danach erneut (Regressionssuite im selben Verzeichnis).
- Binaries: `nativelab.test` d784bdda..., `urbackupos-source-exec` 9e1f9d47..., `restic-ubos.1` 0196ad08... (Profildigest), `rest-server-ubos.1` 438a9ce8...; SHA-256 auf der VM verifiziert.

## Ergebnis (7,56 s PASS; Regressionssuite 7,43/8,56/8,42/4,97 s PASS)

- Der Agentenprozess starb durch das Signal mitten im Backup; gepinnter Launcher und Engine starben mit ihm (PDEATHSIG-Kette, per /proc-Poll belegt). Kein Snapshot des abgebrochenen Laufs, keine uebrig gebliebene native Lock.
- Die stumme getoetete Execution blieb gefencet, solange der Claim gehalten wurde (Completion-Enumeration leer); die abgelaufene Lease fuehrte den produktiven Recovery-Pfad aus: Der Reconciling-Claim behaelt die Execution-Identitaet bei (nur neuer Claim-Token), wird nicht erneut an einen Agenten dispatcht (`BindAgentDispatch` lehnt Reconciling ab).
- Die controllerseitige Safe-Retry-Beendigung (Absent, quiescent) reihte den Job wieder ein; der naechste frische Claim goss eine neue Execution (Attempt 2, laufend), und der Re-Dispatch bot ausschliesslich diese an. Der neugestartete Agentenprozess (frischer Runner) schloss sie ab: genau ein Snapshot mit den Tags der neuen Execution, terminale `ended`-Beobachtung, unabhaengige native Verifikation und Commit durch den serverseitigen Completion-Owner. Kein stale Lock am Ende, `restic check --read-data` gruen.

## Grenzen

- Die Safe-Retry-Beendigung wurde am State-Owner gesetzt (Outcome Absent, quiescent), nicht über einen echten Controller-Runner-Lauf mit Adapter-Inspect; das Inspect-only-Verhalten des Runners fuer Reconciling-Claims ist separat in `internal/nativelab/restic_prune_guard_test.go` belegt. Ein Gesamtablauf ueber den echten Controller-Runner bleibt wie der Produkt-Restore, die unabhaengige Sollprovenienz, die dauerhafte atomare Commit-/Recoveryintegration und der VM-Stromausfallbeleg offen.
- Kein Windows-/QNAP-Bezug, keine Produktfreigabe.
