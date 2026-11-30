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

## Nativer Laufzeitnachweis auf der Labor-VM (30.11., 22:07 MEZ)

Auf `ur-backupos-dev` (UID 1000, transiente User-Unit `ubos-ap03-native-evd1.service`, Standardausgabe ueber private Pipe an `systemd-cat`) liefen beide erweiterten Labortests mit echten Binaries (restic-ubos.1, Digest gemaess Profil; `urbackupos-source-exec` aus dem Stand dieses Branches):

- `TestNativeAgentCompletionVerifiesSnapshotAndResolvesJob` (10,15 s): echte Engine-Verifikation der gebundenen Ausfuehrungsidentitaet; die Belegvertrags-Admission fencet den verifizierten Snapshot ohne terminale Beobachtung (Stiller Teillauf), die aufgezeichnete `ended`-Beobachtung loest ueber `ResolveAgentCompletion` auf; fremde Snapshots und stale Locks blocken.
- `TestNativeAgentRunTiesWatchGrantLauncherAndServerCompletion` (8,78 s): vollstaendige Kette mit produktivem Agentclient — mTLS-Watch, gebundener age-Grant, gepinnter Launcher-Backup (echtes restic, Snapshot `609abb8f…`), der Runner meldet `ended` ueber den aufzeichnenden Transport, die Enumeration nimmt die Ausfuehrung auf, und `ResolveAgentCompletion` committet. Isolierter Journal-Marker-Check bestanden (7 Datensaetze bis Endmarke), Hostjournalfenster sauber (6 Datensaetze, 5 aus der ausfuehrenden Unit), 39 Fixture-Dateien (570.115 Bytes) ohne Klartextmarker, CLI-Restore inhaltsgeprueft.

Uebertragene und SHA-256-abgeglichene Artefakte: Testbinary `b3440d10…`, `urbackupos-source-exec fe039969…`, `restic-ubos.1 0196ad08…` (Profil-Digest). Der Lauf ist Loopback-/Labor-, kein Betriebsnachweis.

## Grenzen und Offenes

- Die Profilaktivierung (`server.New`-Quarantaene) bleibt gesperrt; alte Agenten ohne `ended`-Meldung bleiben dauerhaft gefencet.
- Offen: eigenstaendige Entscheidung zur Reaktivierung der `agent_completion`-Profilaktivierung auf Basis des jetzt vollstaendig belegten Vertrags.
- Keine Produktfreigabe, kein Rollout; `backup_ready` bleibt gesperrt.
