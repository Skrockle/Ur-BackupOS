# Mitarbeit

Zuerst [AGENTS.md](AGENTS.md), Anforderungen und Sicherheitsregeln lesen. Änderungen an Sicherheitsgrenzen benötigen eine dokumentierte Architekturentscheidung. Eigene Produktlogik bleibt in Go.

Die festgelegte Buildwerkzeugkette steht in `.go-version`; die Mindestversion des Moduls in `go.mod`. Mit dieser Go-Version auf dem PATH:

```sh
make check
make fuzz
make dist
```

Windows ohne Make: `go test -count=1 ./...` und `go vet ./...`; Formatierung mit `gofmt`, Cross-Builds über CI. `make dist` baut das vorhandene Modellprüfwerkzeug für Linux amd64/arm64, macOS Intel/Apple Silicon und Windows amd64. Native Tests und echte Backend-/Restoretests bleiben getrennte Nachweise.

Pull Requests gegen `main`, kleine nachvollziehbare Änderungen, sinnvolle Negativtests und REQ-/SEC-Bezüge. CI führt Tests auf Linux, Windows und macOS, Race Detector auf Linux/macOS, Fuzz-Smoke, Formatierung, Vet, bekannte Go-Schwachstellen und Cross-Builds aus. `CI gate` sammelt alle Ergebnisse; ein fehlgeschlagener oder abgebrochener Teil darf nicht grün werden. Actionversionen sind per SHA gepinnt, Updates erfolgen als überprüfbare Dependabot-PRs.

Im aktuell verwendeten GitHub-Tarif ist Branchschutz für dieses private Repository nicht verfügbar (API: HTTP 403). Der CI-Gate ist daher noch keine technisch erzwungene Merge-Sperre. Maintainer müssen Ergebnisse vor dem Merge prüfen. Öffentliches Umschalten oder ein Tarifupgrade erfolgen nicht automatisch.

Keine privaten Schlüssel, Zugangsdaten oder echten Backups einchecken. Standortbezogene Prometheus-Sonderkonfigurationen gehören unter ignorierte lokale Pfade; generische Monitoringintegration bleibt optional. GitHub-Runner haben keine Labornetz-Zugänge oder produktiven Deploy-Secrets.

Der manuelle Workflow `Development release` läuft nur von `main`, prüft den gewählten Stand erneut und erzeugt einen **Draft-Prerelease** mit fünf Entwicklungsbinaries und Prüfsummen. Kein automatisches Deployment und keine Backup-Appliance-Freigabe. SHA256SUMS ersetzt kein signiertes Produktmanifest. Vor einem späteren Produktrelease sind REQ-OPS-001/004, echte Restore-/Abbruchnachweise, Signierung, Komponenteninventar/Lizenzen und Update-/Rückfalltests erforderlich.

Releaseversionen müssen neu sein: Der Workflow legt den Tag atomar am geprüften Commit an; vorhandene Tags werden weder wiederverwendet noch überschrieben. Scheitert danach die Draft-Erstellung, bleibt der Tag erhalten und ein Wiederholungsversuch stoppt. Zustand prüfen und bewusst eine neue Version wählen, keine automatischen Taglöschungen.
