# Unabhängiger nativer Jobabschluss für Agentenläufe

**Stand 24. November 2026:** Der automatische Serveranschluss ist [bis zum unabhängigen Vollständigkeitsbeleg gesperrt](../architecture/2026-11-24-agent-completion-containment.md). `agent_completion` wird vor jeder Stateöffnung ausdrücklich abgewiesen. Der folgende Text und die direkten nativen Labortests beschreiben nicht die aktivierbare Produktionskonfiguration.

AP03/#13 mit AP04/#14, AP05/#15 und AP08/#17; 3. November 2026. Interner Entwicklungsstand, keine Produktfreigabe. Grundlage: [Entscheidung](../architecture/2026-11-03-agent-job-completion.md).

## Implementierter Umfang

Vor dieser Änderung blieb ein Agenten-Backup dauerhaft im Zustand `running`/`reconciling`: Es existierte kein serverseitiger Pfad, der die Abschlussbelege eines Agentenlaufs gegen das server-eigene Repository prüft und den Job auflöst. `DecodeStatus` hat ausdrücklich keine Erfolgsphase, und der lokale restic-Adapter fencet Agenten-Snapshots mit `ErrUncertain`, weil kein lokales Laufzeitjournal existiert. Der Labornachweis behauptete deshalb „kein erfundener Jobcommit“.

Jetzt implementiert:

- `internal/restic/agent_completion.go`: schreibgeschützte, nicht mutierende Verifikation des server-eigenen Repositories über den gepinnten Engine-Lesepfad. Genau ein Snapshot mit passender Ausführungsidentität (ID, Tags instance/policy/job/execution, Hostname/Pfad), roher Snapshot-/Index-Digest und abwesenden nativen Locks; fremde Snapshots werden nie adoptiert. Kein lokales Laufzeitjournal, kein Quellprofil, keine neuen Engineoptionen; das Passwort fließt ausschließlich über den bestehenden Vaultconsumer.
- `internal/state/agent_completion.go`: read-only Owner `AgentCompletionCandidates` — eine Transaktion mit Recovery-Sperre, begrenzter Enumeration (8) laufender bzw. `reconciling` Agenten-Dispatches mit gültigem Claim/Lease/Owner-Epoche/Dispatch-Bindung und letzter Beobachtung nicht `failed`/`awaiting_reconciliation`, je Kandidat über den bestehenden `loadAdmission`/`checkedClaim`-Pfad. Keine Outcome-, Lease- oder Lockänderung.
- `internal/server/agent_completion.go` + Anbindung in `server.go`: verwalteter Abschlussdienst als ausdrückliches Opt-in (begrenzte Durchläufe, monotone Fristen, Trust-Schutz wie `protectLocalJobs`, kein öffentlicher Endpunkt). Pro Ausführung: Leaseerneuerung (joined vor Resolve) → Verifikation → `Store.Resolve` mit `Outcome{Status: Committed, Reference: geprüfte Snapshot-ID, Quiescent: true}`. Fehlende/unklare Belege fencen ohne Auflösung; der Dienst stoppt bei unerwartetem Ende mit Fehler.

## Nachweise und Grenzen

- Eigene Prüfung auf Windows: `go build ./...`, `go vet ./...`, `gofmt -l` und `go test -count=1 ./...` — alle Pakete erfolgreich außer dem vorbestehenden `TestLocalJobsRejectServerTrustInsideAnyWorkerRoot` (`os.Symlink` ohne Windows-Symlink-Privileg). Der Fehler wurde am sauberen Baseline-Commit `d4cf50c` ohne Änderungen identisch reproduziert und ist ein Umgebungsproblem, nicht durch diesen Baustein verursacht.
- Store-backed Tests (State-/Server-Funktionsloop) folgen der bestehenden Konvention und laufen nur auf Linux/macOS; sie wurden auf dem Linux-Bein (Docker, golang 1.27.3) durch den umsetzenden Agenten bestanden — von diesem Arbeitsplatz nicht selbst beobachtet.
- Native Engineintegration (`internal/nativelab/agent_completion_test.go`, Build-Tag `linux && amd64`, Opt-in wie bestehende Labortests) kompiliert (`go vet` unter `GOOS=linux`) und wurde hier nicht ausgeführt; sie muss vor jeder nativen Qualifikationsbehauptung auf dem Lab-Host laufen.
- CI bleibt wegen der dokumentierten Konto-/Ausgabenlimit-Abweisung ohne Nachweis; der tägliche Cron holt den Nachweis nach Limit-Reset nach. Ein CI-Erfolg ersetzt weder Restore- noch Ausfallnachweis.

## Verbleibende Gates

Post-Restart-Verhalten ist dokumentiert fehlzuzustandsicher: Dispatches einer gefenseten früheren Epoche werden nie adoptiert und bleiben im `reconciling` bis zu einem neuen Dispatch-Fluss. Reale mTLS-/Append-only-/Quoten-/Plattformqualifikation, Ausfalltests und der Anschluss an produktive Identität bleiben v1-Gates. Keine Produktfreigabe, kein `backup_ready`, kein öffentlicher Endpunkt aus diesem Baustein.
