# CI und Entwicklungsreleases

Datum: 25. Oktober 2026. Status: für den Entwicklungsstand entschieden auf ausdrücklichen Auftrag zur GitHub-/CI-Einrichtung. Verantwortlich: Codex; unabhängiges Review vor Erstimport. Bezüge: REQ-OPS-001/004; SEC-001/008/011/018/021.

Ergänzung auf neueren Nutzerauftrag: Der folgende manuelle Draftpfad bleibt bestehen. Für automatische native Entwicklungsupdates gilt zusätzlich die [separate TUF-/Rechteentscheidung](2026-10-25-native-development-updates.md). Deren dedizierter Publisher darf nach main-CI signierte Entwicklungsfeeds liefern; Produktionsupdates bleiben gesperrt.

## Entscheidung und Alternativen

GitHub-hosted Runner prüfen den gemeinsamen Go-Quellstand. Rein lokale Tests würden den zentralen Nachweis nicht liefern. Selbst gehostete LAN-Runner würden fremdem PR-Code Zugriff auf das Labornetz geben und werden nicht verwendet. Repository zunächst privat; keine Lizenzvergabe oder öffentliche Veröffentlichung ohne separate Entscheidung.

CI testet native Betriebssysteme, Formatierung, Vet, Race Detector, Parser-Fuzzing, bekannte Go-Schwachstellen und Cross-Builds. Go-Werkzeugkette ist in `.go-version` festgelegt. Abhängigkeiten und Action-Pins werden über Dependabot vorgeschlagen; Updates werden geprüft und nicht automatisch gemergt.

Ein manueller Releasepfad führt die gesamte CI erneut aus und erzeugt ausschließlich einen Draft-Prerelease des Modellprüfwerkzeugs mit Prüfsummen. Keine automatische Installation, keine Host-/Containerupdates. Signiertes Appliance-Manifest, SBOM der späteren Fremdengines und qualifizierte Update-/Restorepfade bleiben für Produktreleases erforderlich.

## Sicherheitsbewertung

1. Schutzgüter sind Quellintegrität, Buildartefakte und Repositoryidentität. Backupdaten, produktive Schlüssel und Speichermedien werden nicht an CI gegeben.
2. PR-Code ist untrusted und läuft auf kurzlebigen GitHub-Runnern. CI-Token ist read-only; Checkout speichert keine Credentials. Kein `pull_request_target`, kein LAN-Zugang.
3. Manipulierte PRs, Abhängigkeiten und Versionsnamen sind relevante Eingaben. Actions werden über volle Commit-SHAs gebunden, govulncheck prüft bekannte Go-Funde. Laufzeiten/Fuzzparallelität sind begrenzt. Ein grüner Scan beweist keine Schwachstellenfreiheit.
4. Nur der Releasejob besitzt `contents: write`, führt nach erfolgreicher CI keinen eigenen Buildcode aus und akzeptiert ausschließlich validierte v0-Versionsnamen. Er läuft ausschließlich auf main. Maintainerrechte bleiben eine mächtige Vertrauensposition; verfügbarer Branchschutz wird aktiviert.
5. Ausschließlich `.build/dist/` wird als Artefakt übergeben; keine unkontrollierten Workspacearchive oder Secrets. Standortbezogene Integrationen sind nicht Bestandteil des Git-Imports. Releasefehler verändern keine Sicherungen oder produktiven Dienste.
6. Restoreformate, Datenbanken und bestehende Archive bleiben unverändert. Ein Draft kann verworfen werden; ein beschädigter Build wird nicht produktiv ausgerollt. Prüfsummen erkennen Übertragungsfehler, bieten alleine keine unabhängige Herausgeberauthentizität.
7. Native Betriebssystemtests ergänzen Cross-Builds. Echte Clientrechte, Dateienmetadaten, native Engines, Abbruch und Restore werden später in ausdrücklich isolierten Integrationstests qualifiziert.
8. GitHub-/Runner-/Maintainerkompromittierung bleibt Restrisiko. Draftartefakte sind Entwicklungsartefakte ohne Produktionsfreigabe. Branchschutz kann tarifabhängig sein; fehlende Erzwingbarkeit wird sichtbar dokumentiert.

## Nachweis und Rückfall

Lokale Befehle, Workflow-Lint, unabhängiges Review und tatsächlicher GitHub-Run werden im [Fortschrittsnachweis](../development/2026-10-25-ci-status.md) getrennt erfasst. Fehler in CI blockieren den gemeinsamen Gate. Es gibt keine Migration von Backupformaten und keinen automatischen Deployment-/Rollbackpfad in dieser Änderung.
