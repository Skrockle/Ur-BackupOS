# UrBackupOS: Testwirksamkeit / Reviewpaket

> **Hinweis (4. Dezember 2026):** Seit dem 3. Dezember 2026 ist GitHub (`Skrockle/Ur-BackupOS`) führend; Gitea ist abgelöst. Der Workflow `ci-assurance.yml` läuft inzwischen auf GitHub Actions (Trigger siehe [CI/CD-Architektur](development/ci-cd-architecture.md)). Der Rollout-Abschnitt unten beschreibt den damaligen Gitea-Plan und ist historisch.

**Damals führend:** `https://git.gozdzik.online/Justus/Ur-BackupOS`, GitHub war nur ein Mirror. Dieses Paket wurde auf einem *Spiegelstand* mit `main=6fd2840` entworfen. Es wurde **nicht** in Gitea installiert, nicht dort ausgeführt und nicht als Beta-Freigabe qualifiziert.

## Enthalten

- `.github/workflows/ci-assurance.yml`: unabhängiger PR-/main-Pflichtcheck, keine Secrets, keine Veröffentlichung, keine Hardwareoperationen.
- `.github/workflows/ci-assurance-manual.yml`: manuelle wiederholte Race-Regression; keine automatische Wiederholung mit Grünfärbung nach Fehlern.
- `tools/python_test_audit.py` + Tests: fail-closed Python-Test-Discovery (null Tests oder Skips = Fehler).
- `tools/ci_assurance.py`: fehlschlagende Sicherheitsbehauptungs-/Evidenzprüfung von AP35.
- `tools/test_ci_assurance.py`: Mutation-Selbsttests mit *absichtlich* beschädigten Assertions.
- `tools/go_test_audit.py` und `tools/test_go_test_audit.py`: machine-readable Go-Testaudit inkl. Negativfällen.
- `tools/go_mutation_probe.py` + Tests + `.github/workflows/ci-mutation-manual.yml`: echte Produktionscode-Mutation im wegwerfbaren Worktree, ausschließlich manuell.

## Nachgewiesen im gelieferten Paket

20 lokale Testfälle erfolgreich, einschließlich negativer Assertions, Count-Widerspruch, leerer Go-Suite und Skips. Diese Tests beweisen, dass der **Auditor** die getesteten Mutationen erkennt, aber nicht, dass das Backup-Produkt korrekt funktioniert.

## Bewusst rotes Gate beim Spiegelstand

Im unabhängigen Review von #35 wurde für den historischen Stand `6fd2840` ein Widerspruch zwischen `runtime_steps_passed=30` und 32 statischen `step()`-Aufrufen festgestellt. Der danach sichtbar aktualisierte GitHub-Spiegel zeigt bereits `runtime_steps_passed=33`; die tatsächlich aktuelle Gitea-Fassung konnte hier nicht abgeglichen werden. Das Evidence-Gate muss Fehler melden, falls tatsächlicher Code und Evidenz noch auseinanderlaufen. Keine harte Behauptung, dass das aktuelle Gitea-Gate rot oder grün wird.

Ein statischer `step()`-Aufruf ist **nicht zwangsläufig** ein ausgeführter Schritt (bedingte Pfade!). Stimmen statischer und dynamischer Count absichtlich nicht überein, muss das Testprotokoll eine explizite Basis und maschinenprüfbare Regeln erhalten. Die Auditregel ist bis dahin bewusst konservativ.

## Gitea-Rollout

1. Auf führendem Gitea-`main` aktuelle Version/CI-Läufe prüfen. Paket in frischen Feature-Branch kopieren; keine vorhandenen Release-, Signier- oder CI-Workflows ersetzen.
2. Gegen die im Branch vorhandenen AP35-Tests/Beweisstruktur abgleichen, insbesondere bereits parallel durch Hermes korrigierte Stellen. Bei Konflikten Quelle der Wahrheit ist **Gitea**, niemals der GitHub-Mirror.
3. `python3 -m unittest discover -s tools -p 'test_ci_assurance.py'` und entsprechend `test_go_test_audit.py` ausführen; dann `python3 tools/ci_assurance.py` und optional `--evidence ...`.
4. PR nach Gitea öffnen. Workflow `Assurance / Testwirksamkeit` muss für PR-HEAD ausgeführt werden; Gitea `main` erst nach einem nachgewiesen grünen Lauf als geschützten Pflichtcheck konfigurieren. Failures nicht per Force-merge umgehen.
5. `ci-assurance-manual.yml` für den bekannten `internal/jobs`-Flake nutzen; Ursache in Go-Tests beheben. Ein Rerun entkräftet einen gefundenen Fehler nicht.
6. Nach Merge GitHub nur über vorhandenes Mirror-Verfahren aktualisieren. Auf GitHub kein unabhängiges Actions-Publishing zulassen.

## Was für eine belastbare Beta-Aussage zusätzlich zwingend fehlt

| Anforderung | Notwendiger Nachweis | Automatisch im neuen PR-Workflow? |
| --- | --- | --- |
| S3 COMPLIANCE Retention und Source-IAM | Realer RustFS-Endpunkt, beide Identitäten, 403, Versionen, Recovery | **Nein**; vorhandener Lab-Qualifikationslauf bleibt nötig |
| Produktiver Adapter-Bucket-Provisionierungspfad | Echte Job-/Vault-/CreateConfiguration-/S3-Anlage mit Policy | **Nein**, #35 offen bis Lauf belegt |
| Restic-Backup/Restore | Synthetische Daten sichern, absichtlich beschädigen, Recovery-Version zurückholen und bytegleich vergleichen | **Nein**; über Lab-Nachweis abzudecken |
| Strom-/HDD-Ausfall und physische Hosts | Kontrollierter Hardwaretest | **Nein**, #36 physisches Gate |
| PKI-Revoke/Rotation über getrennte Hosts | Bereits vorhandener Opt-in-Lab-Test | **Nein**, nicht Teil jedes PRs |
| Leere/skippende reguläre Go-Tests | Machine-readable Prüfung für die gezielte Job-Regression | **Ja**, Teilumfang |
| AP35-Testassertions und Evidenzzählung | Mutationsaudit + statischer Konsistenzcheck | **Ja** (kein Backendtest) |

## Einschränkungen / Nacharbeit

- Die PR-Selbsttests verändern **Test-Quelltext**, nicht den produktiven Go-Code. Zusätzlich enthält das Paket den manuellen Workflow `ci-mutation-manual.yml`, der eine konkrete Go-Sicherheitsprüfung in einem **temporären Git-Worktree** deaktiviert. Wenn `internal/state` trotzdem grün bleibt, scheitert das Mutations-Gate. Dieser echte Go-Mutationslauf konnte hier mangels Repository-Checkout nicht ausgeführt werden. Er darf nicht als bestanden ausgegeben werden.
- Reale `go test -json`-Suites haben legitime Opt-in-Skips. Der Auditor ist strikt; nur **benannte und begründete** Skips sollten in der jeweiligen CI-Stufe erlaubt werden.
- `ci-assurance.yml` ist additiv. Ob und wie sie als required status gelten kann, muss in **Gitea** geprüft werden.
- Relevante Testfälle im Go-Paket `internal/jobs` können umbenannt worden sein. Den exakten Regex vor Merge mit `go test -list . ./internal/jobs` gegen Gitea-HEAD bestätigen.
- `govulncheck`, SAST/Secrets, signierte Updates und Release-Runner-Isolation werden von diesem Paket nicht neu implementiert. Deren vorhandene Jobs bleiben erhalten.
