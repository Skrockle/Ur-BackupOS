# Eigenständiger Quelllauncher mit lokalem Supervisor

AP05/#15 mit AP03/#13 und AP04/#14; REQ-CLIENT-001/002, SEC-006/008/011/016/017/018. Entwicklung auf **Rocky10 192.168.1.119**, Kernel 6.12.0-211.69.1.el10_2.x86_64, Go 1.27.3. Keine Ausführung auf Labor-VM 192.168.1.173. [Vertrag und Sicherheitsprüfung](../architecture/2026-10-30-source-launcher.md).

`cmd/urbackupos-source-exec` ist ein eigenes unprivilegiertes Programm für das ausdrücklich gewählte lokale Live-Dateiprofil. Der Supervisor liest einen streng begrenzten Plan über eine feste Pipe und startet einen getrennten Worker. Dieser validiert die bereits gehaltenen Deskriptoren und die fixierte Engine erneut und ersetzt sich nach Aktivierung der Kernelgrenze direkt durch restic. Kein öffentlicher Netzwerklistener, keine freien Kommandos oder Hooks, kein Datenbank-/Vault-/Ausstellercode im Launcher. `make source-exec` baut diesen Entwicklungsbaustein außerhalb des bisherigen signierten Checker-/Updater-Satzes.

Der vorhandene gemeinsame Profilowner liefert die Quellwurzel. Der vorhandene `agentclient.Watch` liefert über `CurrentOffer` zuletzt bestätigte Metadaten; `sourceexec.Feed` verbindet sie mit dem Supervisor. Neue gemeinsame Metadatenvergleichsfunktion in `agentwire`, kanonische JSON-Namen der lokalen Bindung und unverändertes Controller-Schema 9. Repositorypasswort ausschließlich über Lesepipe, keine Secrets im Plan/Heartbeat oder CLI-Argument.

## Reale Fälle

- Ganze Quellwurzel `.` einschließlich fester literaler Ausschlüsse. Der Testroot enthält absichtlich eckige Klammern: `cache` wird ausgeschlossen, `cache-copy` bleibt erhalten. Snapshot-ID, Sourcehostname, Rootpfad und Executiontags werden unabhängig nachgelesen. Nach Umbenennen der Originalquelle Restore in neues Ziel, Manifestvergleich und vollständiges `check --read-data` erfolgreich. Kein daraus abgeleiteter Vollnachweis für Rootmetadaten, Eigentümer/ACLs oder Snapshotkonsistenz.
- EOF, ausbleibender Heartbeat, Leasefrist, feste Gesamtlaufzeit, fremde Execution und Tod des Supervisors nach tatsächlichem Engine-exec. Eine eigene dünn belegte synthetische 2-GiB-Datei hält den Arbeitsfall offen. Erst echtes Enginebild und vorhandenes Appendlock beobachten, dann den eigenen Worker über pidfd stoppen. Der Supervisor beendet auch diesen angehaltenen Prozess, wartet und hinterlässt keinen neuen Snapshot. Stale-only `unlock` nur an den eigenen Laborressourcen nach bestätigter Prozessgruppenruhe.
- Heartbeats verlängern ein laufendes Fenster und eine bestätigte Lease über deren ursprüngliche Fristen hinaus. Die feste Gesamtlaufzeit bleibt begrenzt. Tests prüfen konkrete Zeitfenster, damit ein fehlender Stopmechanismus nicht durch einen anderen Timer verdeckt wird.
- Echter verschlüsselter-PKI/mTLS-Agent → Watchdog → Feed → Supervisor → Engine: Controller HTTP 503 stoppt die Beobachtung und schließt die Pipe; der native Worker endet zeitnah. Der verwendete TLS-Testendpunkt transportiert nur Angebotsmetadaten. Die Engine schreibt in ein neues lokales Repository; dies ist kein vollständiger produktiver Netzwerkagent.
- Falscher Enginepin, schreibbarer Programmdeskriptor, reguläre Datei statt Passwortpipe, Secret-/Controlalias, Datei als stdin/stdout, falsche Root-/Guardbindung, freie Argumente und direkter Workerbypass werden abgewiesen. Eine zusätzlich mitgegebene fremde Inhaltsfähigkeit wird vor dem Engine-exec entfernt; der Test prüft die tatsächlichen Deskriptoren des eigenen Workers.
- Im tatsächlichen Engineprozess: effektive, permitted, inheritable und ambient Capabilities null; `no_new_privs=1`. Die zunächst aus der Rocky-Anmeldung geerbte inaktive Capability wird ausschließlich im Launcher entfernt. Keine Änderung der Host-Anmeldung oder Systemkonfiguration.

## Fehler zuerst und gemeinsame Grenzen

Ein Regressionstest zeigte, dass die erste Feedfassung den Plan vor der frischen Beobachtung schrieb. Der Test schlug nachweislich fehl; jetzt wird vor dem ersten Byte die vorhandene Watch-Beobachtung geprüft, bei Verlust ohne Startplan geschlossen. Der erste native Start wurde wegen geerbter inheritable Capabilities abgewiesen; explizites Entfernen im eigenen gebundenen Kindthread und die Kontrolle des tatsächlichen Engineprozesses ergänzen die Grenze.

Die neue gehaltene Binärprüfung im gemeinsamen `nativeexec` liest über `ReadAt`/SectionReader statt den gemeinsam genutzten Deskriptoroffset zu verändern. Concurrent-Pinprüfung, unveränderter Offset, abgewiesener RW-Deskriptor und erkannte Inhaltsänderung sind getestet. Bestehende restic-/rest-server-Owner verwenden denselben Prüfer. Der restic-Pinwert bleibt unverändert; die kleine gemeinsame Pinablage vermeidet unnötige Controller-/Vaultabhängigkeiten im Launcher.

## Ausgeführte Abschlussprüfungen

`go test ./...`, `go test -race ./...`, `go vet ./...`, Windows/amd64- und Darwin/arm64-Cross-Builds bestanden. [Go-Racepaketnachweis](evidence/2026-10-30-source-launcher-race.txt). Die konkreten Launcherfälle wurden mit dem normalen CGO=0-Programm erneut geprüft: [51,747 s, alle Fälle bestanden](evidence/2026-10-30-source-launcher-native.txt). Zusätzlich die gesamte native restic-/rest-server-/Vault-/Receipt-/Gateway-/Server-/Restore-/Watchdogmatrix mit einem separat Race-gebauten Launcher ausgeführt: [195,333 s, alle Fälle bestanden](evidence/2026-10-30-source-launcher-full-native.txt). Damit wird auch der neue Supervisor selbst instrumentiert; die fremden fixierten Engines bleiben deren geprüfte native Programme.

Verwendete lokale Entwicklungsbuilds, Go 1.27.3, `-trimpath -buildvcs=true`, Revision d38d480 mit `modified=true` während Entwicklung, nicht signierte Releaseartefakte:

| Build | SHA256 |
| --- | --- |
| Linux/amd64, CGO=0 | `5fef188bd5ee612c6ca3b3b4398c71b86db22c95b9fa91ffee8a794497f7f584` |
| Linux/amd64, Race/CGO=1 | `c89238dd8ed530d5cf77f4aedeaa1872258a6c755788ea63c7fe6f0431552df5` |

Die Buildprüfung weist nur `golang.org/x/sys` als Drittmodul im Launcher aus; Controller, SQLite, age/Vault und Aussteller werden nicht eingebunden. Eine neue CI-Abhängigkeitsprüfung verhindert deren versehentliche Rückkehr; deren lokale `go list -deps`-Prüfung bestand. Die normalen und Raceprogramme wurden ausdrücklich über Pfad **und** SHA256 für das Labor ausgewählt. Der signierte Checker-/Updater-Komponentensatz wurde nicht erweitert.

Aktueller `govulncheck`-Quellscan: keine betroffenen aufgerufenen Funktionen, keine betroffenen importierten Pakete; ein nicht aufgerufener Modulbefund bleibt explizit ausgewiesen. [Scan](evidence/2026-10-30-source-launcher-vuln.txt). Kein pauschales Sicherheits- oder Releaseurteil daraus.

Der [detaillierte Scan](evidence/2026-10-30-source-launcher-vuln-verbose.txt) identifiziert diesen Modulbefund als GO-2026-5932: das nicht mehr gepflegte OpenPGP-Paket in `golang.org/x/crypto`. Das Modul wird für andere APIs benötigt; das betroffene Paket ist laut vollständigem lokalem `go list -deps ./...` nicht importiert. Die bestehende CI-Sperre für dessen Import bleibt erhalten. Keine behebbare genutzte Schwachstelle wird dadurch für erledigt erklärt.

## Verbleibende Produktintegration

Der Launcher selbst ist keine Claim-/Secret-/Commitautorität. Die gemeinsame dauerhafte Job-/Dispatch-/Profil-/Mount-/Vault-/Receiptkette muss den Produktstart noch vollständig anbinden; keine Jobfreigabe aus PID oder Exitcode. Ein privilegierter unabhängiger Freeze-/Snapshothelper mit atomarer Sessioninvalidierung und nachgewiesenem Thaw ist weiterhin offen. Dieses erste Profil läuft ohne Root/Capabilities und ersetzt keine erforderlichen privilegierten Lese-/Snapshotprofile.

Agent-/Hostabsturz und Wiederanlauf einschließlich fehlender Hardware, vollständige Metadaten-/Plattformmatrix, Netzwerkbackendprofil, gesicherte Installation/Updates, reale VM- und Sicherheits-/Betriebsabnahmen bleiben Pflicht. Kein AP03-/AP04-/AP05-Abschluss und keine v1-Freigabe aus diesem Entwicklungsblock.

## Native Startfrist und verschärfte Messgrenze

[Startfensterblock](2026-10-30-source-start-window.md): private StartBefore-Frist vor dem eigentlichen Engine-exec und gemeinsame monotone Kernel-Frist über beide Prozesse. Laufende Backups werden beim Fensterende nicht abgebrochen. Unbekannte FDs werden zusätzlich vor dem Workerübergang begrenzt; die native Messung bestätigt jetzt den tatsächlichen SIGSTOP vor FDprüfung. Erster fehlgeschlagener Gesamtlauf und untersuchte Grenzen bleiben dokumentiert, anschließende vollständige native Racematrix bestanden. Dauerhafte Remote-Fristbindung und Agent-/Poolfreigabe bleiben offen.
