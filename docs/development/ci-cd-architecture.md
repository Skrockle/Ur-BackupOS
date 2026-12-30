# CI/CD-Architektur

Stand: 15. November 2026. Gilt zusammen mit [AGENTS.md](../../AGENTS.md), dem [Anforderungskatalog](../requirements/software-requirements.md) und den [Sicherheitsanforderungen](../security/security-requirements.md). Dieses Dokument beschreibt die Aufteilung von Fast CI, zielgerichteten Prüfungen und Full CI, die Publish-Gates und die Cache-Strategie; es behauptet keine Produktfreigaben.

## Ziel und Grenzen

Die frühere Pipeline führte bei nahezu jedem relevanten Commit sämtliche Prüfungen aus (Voll-Testjob ca. 14–15 min, Race und Coverage ca. 7 min). Ziel der Aufteilung ist schnelle Rückmeldung bei jedem relevanten Commit, zielgerichtete Zusatzprüfungen nach Abhängigkeit und vollständige Validierung täglich, vor Releases und bei kritischen Änderungen. Sicherheitskritische Tests, Release-Prüfungen, Signierung und die bestehenden Schutzmechanismen sind unverändert erhalten.

## Umzug auf GitHub (3. Dezember 2026)

Seit dem 3. Dezember 2026 ist GitHub (`Skrockle/Ur-BackupOS`, öffentlich) das führende Repository; Gitea (`git.gozdzik.online`) ist abgelöst, sein Push-Spiegel ist abgeschaltet. Alle Workflows laufen auf GitHub-gehosteten Runnern (`ubuntu-latest`, `windows-latest`), die für öffentliche Repositories kostenlos sind. Die Abschnitte unten zu Gitea-Läufen, Hardware-Runnern und Gitea-Cache sind historischer Nachweis.

Damit Laufzeit sparsam bleibt, auch falls das Repository je wieder privat wird:

- Fast CI und Assurance laufen auf Pull Requests (nicht auf Entwürfen; Start mit „Ready for review“ oder per `workflow_dispatch`). Reine Doku-Änderungen (`docs/**`, `*.md`) lösen weder auf Push noch auf Pull Request einen Lauf aus.
- Nach dem Merge läuft auf `main` nur der schnelle Job (fmt, Unit, Vet, Cross-Compile); der zielgerichtete Race-/Browser-Job lief bereits auf dem Pull Request. Direkte Pushes auf `main` deckt die nächtliche Full CI mit der vollen Race-Suite ab.
- Assurance läuft nur bei Änderungen an `tools/**`, `scripts/**`, `internal/jobs/**`, `docs/development/evidence/**`, `.go-version`, `go.sum` oder dem eigenen Workflow.
- `concurrency` bricht ältere Fast-CI- und Assurance-Läufe desselben Refs ab, auch auf `main`. Full CI, Publishing und Cleanup brechen nie ab.
- Go-Modul- und Build-Cache (`setup-go`, Schlüssel `go.sum`) ist in allen Go-Jobs aktiv.
- Engine-Pin-Watcher wöchentlich (Montag 05:43 UTC); Hardware-Runner-Diagnose nur manuell; Dependabot monatlich und je Ökosystem gruppiert; Artefakte 7 Tage.
- Entwicklungskanal: veröffentlicht auf GitHub-Releases (Tag über `git/refs`, Release über `gh`). Die Sequenz ist `run_number + 1000`, damit sie über den letzten Gitea-Feed (`dev-523`) hinaus monoton steigt.
- Benötigte Secrets: `DEVELOPMENT_TUF_KEYS` (Signierung), optional `AUTOMATION_TOKEN` (Pull Requests des Engine-Pin-Watchers lösen sonst keine CI aus).

## Workflows

| Workflow | Datei | Trigger | Inhalt |
| --- | --- | --- | --- |
| Fast CI | `.github/workflows/ci.yml` | Push auf `main` und Pull Request (jeweils ohne `docs/**` und `**.md`; Race-/Browser-Job nur auf Pull Request), `workflow_dispatch` | Unit-Suite ohne `-short`, Vet, fmt-check, Cross-Compile-Smoke, zielgerichtete Race-/Browser-Tests |
| Full CI | `.github/workflows/ci-full.yml` | täglich 03:17 UTC (wie bisher), `workflow_dispatch`, `workflow_call` (Release-Verify), Push auf `main` bei kritischen Pfaden | Bisherige Prüfungen vollständig: Unit, Race + Coverage, Fuzz, `govulncheck`, Browser-Integration, Cross-Builds, Workflow-Lint, Gate, Development-Publishing |
| Development release | `.github/workflows/release.yml` | `workflow_dispatch` von `main` | Verify über Full CI (`workflow_call`), danach Draft-Prerelease wie bisher |
| Publish native development updates | `.github/workflows/development-updates.yml` | `workflow_call` ausschließlich aus der Full CI | Signierter TUF-Feed, Tag und Release wie bisher |
| Hardware Runner Diagnose | `.github/workflows/Hardware Runner Diagnose.yml` | `workflow_dispatch` | unverändert (Dokumentationsexemplar) |

Dokumentationsänderungen lösen weder Fast CI noch Full CI aus; der tägliche Full-CI-Slauf hält den signierten Entwicklungskanal aktiv.

## Fast CI

Enthalten bei jedem relevanten Commit:

- `make fmt-check` (gofmt über `cmd` und `internal`).
- `go test -count=1 ./...` — die vollständige Unit-Suite.
- `go vet ./...` (kompiliert den gesamten Baum für linux/amd64).
- Cross-Compile-Smoke: `GOOS=windows GOARCH=amd64` und `GOOS=darwin GOARCH=arm64` über `./...` — ersetzt den Wert der pausierten Windows-/macOS-Testbeine auf Kompilebene; vollständige Cross-Builds mit Prüfsummen bleiben in der Full CI (`make dist`).
- Zielgerichtete Race- und Browser-Tests (siehe unten).

`go test -short` ist bewusst nicht im Einsatz: nur ein einziger Test im Baum berücksichtigt `testing.Short` (`TestCatalogDisplayBoundsEncodedExpansion`, 64-MiB-Encoded-Budget-Boundary), `-short` würde also genau diesen sicherheitsrelevanten Boundary-Test stumm überspringen. Opt-in-Nativ- und Browserprobes (`URBACKUPOS_NATIVE_UPDATE_TEST`, `URBACKUPOS_BROWSER_*`-Fixtures) überspringen mit ausdrücklicher Meldung by design; die Full CI setzt beide Umgebungsvariablen und führt sie aus.

## Zielgerichtete Prüfungen (Fail-closed)

Der `targeted`-Job der Fast CI berechnet die geänderten Pfade (Push: `github.event.before` → `github.sha`; PR: `base...HEAD`) und führt die zugeordneten Prüfungen aus:

| Geänderte Pfade | Zusätzliche Prüfungen |
| --- | --- |
| `internal/state/**` | `go test -race ./internal/state` — SQLite-, Persistenz- und Recovery-Tests |
| `internal/jobs/**` | `go test -race ./internal/jobs` — Jobsteuerung, Retry, Race |
| `internal/restic/**` | `go test -race ./internal/restic` — Backup-, Restore- und Recovery-Tests |
| `internal/server/**`, `tools/browser-*` | Browser-Integration (`tools/browser-probe.sh`); Server-Tests laufen in der Unit-Suite |
| `internal/pki/**`, `internal/secrets/**`, `internal/updates/**`, `internal/witness/**`, `internal/agentgrant/**` | Unit-Suite deckt sie ab; kritische Pfade lösen zusätzlich die Full CI aus |
| `.github/workflows/**` | Workflow-Lint (läuft in beiden Workflows) |
| alle übrigen Pfade | **Fail-closed:** volle Race-Suite `go test -race ./...` |

Jede Race-Prüfung des targeted-Jobs — auch der fail-closed Fallback über `./...` — setzt `-timeout=20m`. Gemessen am 30. November 2026 brauchte `go test -race ./internal/state` im targeted-Job einmal 8 min 36 s (Rerun eines identischen Commits) und traf im ersten Versuch das Go-Standardlimit von 10 Minuten pro Paket (Panic `test timed out after 10m0s`), weil der Unit-Job parallel denselben Runner belastet. Ein zweiter Lauf desselben Tages ohne jede State-Codeänderung traf dasselbe Limit im Fail-closed-Fallback `./...` (600,059 s) — deshalb gilt das höhere Limit für beide Pfade. Die frühere Einzelmessung von ca. 255 s gilt nur für einen unbelasteten Runner. Das höhere Paketlimit schwächt keine Prüfung: Race Detector, Testumfang und Fail-closed-Auswahl bleiben unverändert, ein echter Hänger bricht weiterhin nach 20 Minuten ab.

Fail-closed-Regel: leerer Diff, unbekannter `before`-SHA (Force-Push, erster Push), Nicht-Push-Event (`workflow_dispatch`), Erkennungsfehler oder Änderungen an gemeinsam genutzten Komponenten (`identifiers`, `privatefs`, `strictjson`, `agentwire`, `buildinfo` und alle nicht zugeordneten Pfade) führen zur vollen Race-Suite. Ein Fehler in der Änderungserkennung kann kein grünes Ergebnis durch ausgelassene Tests erzeugen.

Die Zuordnung beruht auf der Reverse-Dependency-Analyse des Baums: `internal/state` wird von `jobs`, `restic` und `server` importiert, `internal/restic` von `server`, `internal/jobs` von `restic` und `server`.

## Full CI

Die Full CI führt alle bisherigen Prüfungen unverändert aus: Unit-Tests, vollständiger Race Detector mit Coverage, Fuzz-Smoke (`make fuzz`), `govulncheck` mit den Dependency-Invarianten (OpenPGP-Ausschluss, Source-Launcher-Grenzen), Browser-Integration, Native-Update- und Rollback-Test, Cross-Builds mit Prüfsummen und getestetem Publisher, Workflow-Lint mit actionlint und der CI gate, der jede Teilergebnis erzwingt.

Kritische Pfade, die zusätzlich zur Fast CI sofort die vollständige Validierung auslösen: `.github/workflows/**`, `.go-version`, `go.mod`, `go.sum`, `Makefile`, `deploy/**`, `internal/pki/**`, `internal/secrets/**`, `internal/updates/**`, `internal/witness/**`, `internal/agentgrant/**` — die TUF-Vertrauenskette, Security-Komponenten, Release-Infrastruktur und die CI-Definition selbst. Alle übrigen Pfade validieren über die Fast CI plus den täglichen Schedule-Lauf; `internal/state` erhält zusätzlich die zielgerichteten Race-/Recovery-Tests innerhalb Minuten und die vollständige Validierung täglich.

Ausführung: täglich um 03:17 UTC, manuell über `workflow_dispatch`, verbindlich vor Releases über `workflow_call` aus dem `Development release`-Workflow und bei kritischen Pfaden. Die Coverage-Anforderungen entsprechen vollständig der früheren Pipeline; alle früheren Jobs (`test`, `quality`, `security`, `build`, `gate`, `development-update`) sind erhalten.

## Release- und Publishing-Gates

- `Development release` (manuell von `main`): Verify ruft die Full CI für denselben Commit-SHA auf (`workflow_call`, `release_verify: 'true'`), danach Draft-Prerelease mit atomarem Tag-Anhang wie bisher. Ohne grüne Full-Validierung für denselben SHA wird nichts veröffentlicht.
- Full-CI-`gate`: erzwingt `success,success,success,success` über alle vier Jobs.
- `development-update`: veröffentlicht den signierten Entwicklungskanal ausschließlich für direkte Runs auf `main` (Push, Schedule, Dispatch). Beim Release-Verify (`workflow_call`) bleibt der Job über den expliziten Input `release_verify` übersprungen.
- `development-updates.yml` prüft den Input `publish_dev_channel` fail-closed: ohne den wörtlichen Wert `'true'` wird nicht veröffentlicht.
- Signierung, TUF-Vertrauenskette, Artefaktprüfung (`sha256sum --check`), unveränderliche Versionsnamen und der Draft-zuerst-Publish-Ablauf sind unverändert.

Der frühere `github.workflow == 'CI'`-Vergleich wertete auf dieser Gitea-Instanz nicht wie beabsichtigt aus: seit der Gitea-Migration (letzte veröffentliche Version war Run 62 vom 28. Oktober auf GitHub) wurde `development-update` in jedem Gitea-Lauf still übersprungen, obwohl Gate und Schedule grün waren. Der Ersatz über explizite `workflow_call`-Inputs ist in den Run-Protokollen sichtbar und scheitert geschlossen, wenn der Workflow ohne die Inputs aufgerufen wird.

## Caching

Vor der Umstellung nutzten alle `setup-go`-Schritte `cache: false` — jede Ausführung lud Module neu und kompilierte ohne Build-Cache. Jetzt:

1. Go-Module: `setup-go` mit `cache: true` und `cache-dependency-path: go.sum` cacht das Modulverzeichnis; der Schlüssel enthält Go-Version (aus `.go-version`), Betriebssystem und die go.sum-Prüfsumme.
2. Go-Build-Cache: dasselbe Setup cacht `GOCACHE` einschließlich Race-kompilierter Artefakte; nach der ersten vollen Race-Ausführung sind Race-Rekompilierungen warm.
3. Persistenz: die Runner führen Jobs in Docker-Containern aus und starten danach neu (`GITEA_RUNNER_ONCE=1`); der Cache liegt im Runner-Verzeichnis außerhalb der Jobcontainer und überlebt Neustarts. Keine Host-Mounts in die Jobcontainer, keine privilegierten Container.
4. Gemeinsamer Cache: beide Hardware-Runner (`gitea-hw-01`, `gitea-hw-02`) erzeugen Cache-Einträge unter denselben Schlüsseln. Nachgewiesen an Run 100 (kalt): `Cache is not found` → `Cache saved with the key setup-go-Linux-x64-ubuntu24-go-1.27.4-70fcaaa8…` (262 MB, 273 MB/s). **Über-Lauf-Wiederverwendung wurde nicht beobachtet:** Run 110 auf derselben Ref `main`, 24 Minuten nach Run 109, fand den Eintrag mit identischem Schlüssel nicht und speicherte ihn erneut. Das Muster passt zu getrennten Cache-Verzeichnissen je Runner-Prozess (beide Prozesse auf `gitea-runner-hw01`, jeder mit eigenem Cache-Server); ein Job auf dem anderen Runner findet den Eintrag nicht. **Manueller Schritt (Runner-Konfiguration, außerhalb dieses Repositories):** beiden Runner-Prozessen denselben Cache-Server zuweisen (gleiche `cache.dir` beziehungsweise `cache.external_server` in der Runner-Konfiguration), damit Cache-Einträge zwischen `gitea-hw-01` und `gitea-hw-02` lesbar sind; danach sollten warme Läufe die Kalter-Kompilierung-Zeiten deutlich senken (Sandbox-Referenz: Unit-Suite 26 s warm gegenüber Minuten kalt).
5. Schlüssel: `setup-go`-Standard (`<os>-go-<version>-<go.sum-hash>`) plus ausdrücklicher `cache-dependency-path`; Architektur ist konstant amd64.
6. Nicht vertrauenswürdige Pull Requests: Cache-Einträge sind an den Branch gebunden; das Repository ist privat, Pull Requests stammen aus eigenen Branches, und `persist-credentials: false` bleibt überall gesetzt. Kein Cache-Zugriff aus fremden Forks.
7. Go-Build-Cache auf dem Runner: `gitea-vm-01` führt Jobs direkt auf seinem System aus, `GOCACHE` bleibt also zwischen den Läufen liegen. Am 30. Dezember 2026 war er 46 GB groß, die Platte voll und jeder Lauf rot. `tools/go-cache-limit.sh` räumt deshalb am Anfang der Läufe auf, sobald er größer als 10 GiB ist. Es löscht nur Einträge, die seit mindestens drei Stunden unbenutzt sind; parallel laufende Jobs (höchstens 90 Minuten) verlieren nichts. `go clean -cache` täte das nicht. Der Freigabe-Workflow verlangt vor dem Bau zusätzlich 15 GiB freien Platz.
8. Temporäre Dateien: Die Linux-Tests laufen mit `TMPDIR=/var/tmp`. Auf `gitea-vm-01` schlugen am 30. Dezember 2026 zehn Tests fehl, die auf einem kleinen `tmpfs` genauso fehlschlagen: Es hat keine beständige Dateisystemkennung, und die Konfigurationssicherung verlangt 1 GiB freien Platz.
9. Übrige Größenbegrenzung, Aufbewahrung und Bereinigung: der Cache-Umfang wird vom Runner bzw. der Gitea-Instanz verwaltet; Begrenzung und Bereinigung sind server-/runnerseitig konfiguriert und nicht Teil dieses Repositories.

## Laufzeiten

Vor der Umstellung (Gitea-Run 98, 15. November, kalter Cache, `cache: false`):

| Prüfung | Dauer |
| --- | ---: |
| Vollständiger Testjob | 15 min 26 s |
| Race und Coverage (Step) | ca. 7 min |
| Formatting und Fuzz | 4 min 37 s |
| Cross-platform Builds | 4 min 32 s |
| Go vulnerability scan | 1 min 19 s |
| Gesamter Gate-Lauf | ca. 16 min |

Nach der Umstellung (alle Läufe kalter Cache auf der Hardware, 15. November):

| Prüfung | Vorher | Nachher |
| --- | ---: | ---: |
| Fast CI — Unit/Vet/Formatting (Push, Run 109) | Teil des 15-min-Testjobs | 6 min 59 s |
| Fast CI — Targeted Race/Browser (Push, Run 109) | – | ~10 min (Jobs-Race, Server-Tests, Browser-Probe) |
| Full CI — vollständiger Testjob (Run 108) | 15 min 26 s (Limit 15 min, mehrfach überschritten) | 20 min 11 s |
| Full CI — Formatting und Fuzz (Run 108) | 4 min 37 s | 4 min 42 s |
| Full CI — Cross-platform Builds (Run 108) | 4 min 32 s | 4 min 39 s |
| Full CI — Go vulnerability scan (Run 108) | 1 min 19 s | 1 min 25 s |
| Fast CI — PR-Lauf (Run 107) | – | fast 6 min 34 s, targeted 7 min 15 s |

Der relevante Rückgewinn ist die Rückmeldezeit für normale Commits: statt eines 15–16-minütigen Komplettlaufs erhält ein relevanter Commit nach ca. 7 min ein vollständiges Unit-/Vet-/Format-/Cross-Compile-Ergebnis und parallel die zielgerichteten Race-/Browser-Prüfungen; die vollständige Validierung läuft täglich um 03:17 UTC und bei kritischen Pfaden. Interne Messung auf der Sandbox mit warmem Build-Cache: vollständige Unit-Suite 26 s, Cross-Compile-Smoke 6 s, Vet 0,5 s — die CI-Zeiten der früheren Pipeline waren überwiegend Kalter-Kompilierung-Aufwand durch `cache: false`. Warme Cache-Läufe auf derselben Ref wurden zusätzlich gemessen (siehe unten).

`internal/state` (Sandbox, ohne Race): 274 Tests, 26 s Summe; langsamer Einzeltest `TestConfigurationAtomicPlanAuditQuotaAndRecovery` 9 s. Unter dem Race Detector allein ca. 255 s (Beobachtung aus der früheren Pipeline); SQLite läuft mit WAL, `synchronous(FULL)` und begrenzter Datenbankparallelität — diese Einstellungen sind unverändert und wurden nicht zur Beschleunigung abgeschwächt.

## Sicherheitsgrenzen

Unverändert erhalten: vollständiger Race Detector und Coverage in der Full CI, Fuzz-Smoke, `govulncheck` mit Dependency-Invarianten, Browser-Integration mit synthetischem mTLS, Native-Update- und Rollback-Test, Cross-Builds mit Prüfsummen, signierter TUF-Development-Kanal mit Online-Key aus den Secrets, atomare Tag-Anhänge, Draft-zuerst-Publish, SHA-gepinnte Actionversionen, `persist-credentials: false`, unprivilegierte Jobcontainer ohne Docker-Socket, täglicher Schedule-Lauf um 03:17 UTC.

Keine Prüfung wurde entfernt, keine Persistenzgarantie abgeschwächt und kein Timeout ignoriert. Der einzige Testfix (deterministisches Abwarten statt fixem 30-ms-Schlaf in `TestAgentCompletionServiceLeavesClaimFencedOnUnclearEvidence`) stärkt die Determinismus und behält alle Schutzassertionen.

## Offene Punkte und Risiken

- Die Workflow-Verkettung des Entwicklungskanals ist nachgewiesen (Run 108 auf `main`): Gate grün → `development-update` lief → reusable Workflow expandierte → Artefakte flossen über `workflow_call` → Prüfsummen grün → Signierung. Die Signierung scheitert an dem fehlenden Repository-Secret `DEVELOPMENT_TUF_KEYS`: die Gitea-Instanz hat keine Actions-Secrets (das Secret existierte nur auf GitHub, letzte dev-Publikation Run 62 vom 28.10.). Das Verhalten ist fail-closed korrekt — ein fehlendes Secret erzeugt einen fehlgeschlagenen Publish, keine unsignierte Veröffentlichung. **Manueller Schritt:** `DEVELOPMENT_TUF_KEYS` als Repository-Secret in den Gitea-Repo-Einstellungen anlegen (Offline-Root-Key bleibt außerhalb); danach veröffentlicht der nächste direkte Full-CI-Lauf auf `main` den signierten Entwicklungskanal.
- Die Cache-Wiederverwendung über Läufe hinweg setzt den Runner-seitigen gemeinsamen Cache-Server voraus (siehe Caching, manueller Schritt); bis dahin startet jeder Lauf kalt.
- Die Playwright-Browserbinärdateien werden pro Full-CI-Lauf neu geladen; ein `actions/cache`-Schritt wäre möglich, sobald eine für diese Instanz verifizierte SHA-gepinnte Actionversion vorliegt.
- `Hardware Runner Diagnose.yml` nutzt ungepinnte Actionversionen (`checkout@v4`, `setup-go@v5`) und bleibt als Dokumentationsexemplar unverändert.
