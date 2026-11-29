# AP05: RED→GREEN zur Abschlusssperre gegen späte Negativbeobachtungen

29. November 2026, Gitea #8. [Vorläufige Entscheidung](../architecture/2026-11-29-agent-completion-observation-barrier.md). Bearbeitet wird ausschließlich das Fenster zwischen Kandidaten-Enumeration und Resolve im unabhängigen Agentenabschluss. Kein neuer Abschlussbeleg, keine Reaktivierung des automatischen Profils, kein Restore-, Netzwerk- oder Schemaanteil.

## Ausgangsbefund

Der am 23. November mit dem produktiven Agentclient dokumentierte Fall (Issue-Kommentar 897) war nach der Profilsperre vom 24. November weiterhin im Code vorhanden: `agentCompletionService.complete` nahm einen zuvor enumerierten Kandidaten und rief nach erfolgreicher nativer Prüfung direkt `Store.Resolve` mit `Status: Committed` und `Quiescent: true`. Eine danach gespeicherte `failed`-Beobachtung wurde nicht mehr gelesen.

## RED

Zuerst der fehlschlagende Regressionstest auf Dienstebene: ein Verifier, der den Exit-3-Fehlerreport (`phase: failed`, `error_code: native_failure`) während der Prüfung über den echten Statusowner speichert und danach eine gültige Snapshotidentität zurückgibt. Gegen den unveränderten Produktpfad (`Store.Resolve`):

```
--- FAIL: TestAgentCompletionServiceRefusesCommitAfterLateFailedReport (0.04s)
    agent_completion_test.go:349: late failed observation still committed the agent job succeeded
```

Der Job wurde trotz gespeichertem Fehlerreport `succeeded` und gab die Ressourcensperren frei. Zweiter RED-Beleg auf State-Ebene: `Store.ResolveAgentCompletion` existierte nicht (`vet: ... s.ResolveAgentCompletion undefined`).

## GREEN

- `internal/state/jobs.go`: `Resolve` und der neue `ResolveAgentCompletion` teilen sich `resolve`; nur der Agentenpfad aktiviert die zusätzliche Admission.
- `internal/state/agent_completion.go`: `checkedAgentCompletionObservation` liest in derselben Transaktion Dispatchzeile (Execution, Job, Policy, Owner-Epoche) und Beobachtung; `failed`/`awaiting_reconciliation`, fremde Epoche, fehlende Identität oder undekodierbare Belege lehnen ab.
- `internal/server/agent_completion.go`: der Abschlussdienst löst ausschließlich über `ResolveAgentCompletion` auf.

State-Fälle (`go test ./internal/state -run TestAgentCompletion -count=1 -v`):

```
--- PASS: TestAgentCompletionResolveRejectsNewerNegativeObservation (0.03s)
--- PASS: TestAgentCompletionResolveCommitsWithNonNegativeObservation (0.04s)
--- PASS: TestAgentCompletionResolveFailsClosedOnUnboundDispatch (0.05s)
```

Dienst-Fälle (`go test ./internal/server -run TestAgentCompletion -count=1 -v`): alle acht bestanden, darunter

```
--- PASS: TestAgentCompletionServiceResolvesVerifiedAgentJob (0.07s)
--- PASS: TestAgentCompletionServiceRefusesCommitAfterLateFailedReport (0.03s)
```

Der Positivfall bleibt unverändert: Fortschrittsbeobachtung (`uploading`) sperrt nicht, die verifizierte Snapshotidentität wird als Referenz committed und die Locks werden freigegeben.

## Grenzen

- Kein nativer Laufzeitlauf (Labor-VM / gepinnte restic-Engine) in diesem Abschnitt; die Prüfungen laufen mit dem synthetischen Repository-Ersatz hinter dem bestehenden Verifier-Interface.
- Die Sperre belegt keinen unabhängigen Vollständigkeits- oder Prozessendnachweis: ein Exit-3-Lauf ohne beim Server ankommenden Fehlerreport bleibt offen. Das automatische `agent_completion`-Profil bleibt gesperrt.
- Windows-/Plattformqualifikation und Produktrestore unberührt; keine Produktfreigabe.
