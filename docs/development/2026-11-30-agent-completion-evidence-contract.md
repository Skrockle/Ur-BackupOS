# AP05: Belegvertrag terminale ended-Beobachtung umgesetzt

30. November 2026, Hermes. Gitea #8; Umsetzung der Entscheidung [2026-11-30-agent-completion-evidence-contract.md](../architecture/2026-11-30-agent-completion-evidence-contract.md). Keine Reaktivierung der `agent_completion`-Profilaktivierung; die Quarantaene vom 24.11. bleibt bestehen.

## Ausgangspunkt (RED)

- `agentwire.DecodeStatus` lehnte die Phase `ended` ab.
- Der Runner meldete nach jedem Laufende `awaiting_reconciliation` (Sequenz 2) und warf das `Wait()`-Ergebnis weg.
- `Store.ResolveAgentCompletion` und `AgentCompletionCandidates` liessen jede Beobachtung ausser `failed`/`awaiting_reconciliation` zu — einschliesslich fehlender (stiller) und reinen Fortschritts: Ein Exit-3-Lauf ohne zugestellten Report haette mit gueltigem Snapshot committet.

## Umsetzung (GREEN)

- Wire: `ended` ist zulaessige Phase ohne `error_code`; mit `error_code` abgelehnt.
- Runner (`internal/agentrun`): sauberes `Wait()` meldet `ended` (Sequenz 2); `Wait()`-Fehler meldet `failed`/`native_failure`; ein abgeschnittener Watchdog (`CurrentOffer`-Fehlschlag oder Beobachtungskontext beendet) meldet `awaiting_reconciliation`. Die `observed`-Rueckfrage wird dafuer mit einer atomaren Lost-Markierung umwickelt, weil `FeedHeartbeats` die normale Abschaltung und den Watchdogverlust mit demselben Fehler meldet.
- Aufzeichnung (`state.RecordAgentStatus`): nach `ended` wird nur noch eine `failed`-Korrektur hoeherer Sequenz angenommen; Fortschritt und zweite `ended`-Meldung werden abgelehnt.
- Grant (`state`): nach `ended` erhaelt dieselbe Ausfuehrung keine neue Grant-Ausgabe (kein Zweitlauf nach Agentenneustart).
- Admission (`state.checkedAgentCompletionObservation`): die letzte dauerhafte Beobachtung muss exakt `ended` sein; `AgentCompletionCandidates` filtert entsprechend. Fehlende, stumme, fehlgeschlagene und abgleichspflichtige Letztzustaende fencen.

## Nachweise

- `internal/agentwire`: `TestEndedCarriesNoErrorCode` (Annahme ohne, Ablehnung mit Fehlercode).
- `internal/agentrun`: `TestStatusBindsToRecheckedOfferAndIdenticalRepeatStaysAccepted` (endet jetzt mit `ended`), `TestExecuteReportsFailedTerminalOnWaitError` (`failed`/`native_failure`), `TestWatchdogStopEndsLauncherThroughControlEnd` (Schnitt bleibt `awaiting_reconciliation`).
- `internal/state`: `TestAgentCompletionResolveRequiresEndedTerminalObservation` (Fortschritt allein fencet, `ended` laesst den verifizierten Commit zu), `TestAgentCompletionResolveFencesWithoutAnyObservation` (Stille fencet), `TestAgentCompletionCandidatesRejectProgressObservations`, `TestAgentCompletionResolveRejectsLateFailedAfterEnded` (spaete failed-Korrektur sperrt), `TestEndedObservationAdmitsOnlyFailedCorrections`.
- `internal/server`: `TestAgentCompletionServiceResolvesVerifiedAgentJob`, `TestAgentCompletionServiceLeavesClaimFencedOnUnclearEvidence` und `TestAgentCompletionServiceRefusesCommitAfterLateFailedReport` laufen gegen die neue Vertragsschicht.
- Volle Suite: 43 Pakete ohne Befund (`go test ./...`), `go vet ./...`, `make fmt-check`, `doc-audit.py` OK.

## Grenzen und Offenes

- Kein nativer VM-Laufzeitnachweis: Agent, Watchdog und Abschlussdienst liefen nur in den Portablen-Suiten bzw. Fakes.
- Die Profilaktivierung (`server.New`-Quarantaene) bleibt gesperrt; alte Agenten ohne `ended`-Meldung bleiben dauerhaft gefencet.
- Keine Produktfreigabe, kein Rollout; `backup_ready` bleibt gesperrt.
