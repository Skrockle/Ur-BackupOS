# Nativer Entwicklungskanal

Stand: 25. Oktober 2026. [Architektur/Sicherheitsgrenzen](../architecture/2026-10-25-native-development-updates.md), [Umsetzungsplan](../superpowers/plans/2026-10-25-native-development-updates.md). Diese Anleitung betrifft zunächst `urbackupos-check` und `urbackupos-update` aus demselben Go-Modul, keine produktiven Backend-/Datenbank-/Hostupdates.

## Ablauf

Die bestehende CI prüft Linux, macOS und Windows, Race Detector, Vet, Formatierung, Fuzz-Smoke, Go-Advisories und fünf Cross-Builds. Linux/macOS führen zusätzlich einen nativen Update-/Rückfalltest mit tatsächlich gebauten Go-Programmen aus. Nur CI von main darf nach grünem Gate signieren: bei Push, täglichem Zeitplan oder explizitem main-CI-Start. Wiederverwendete CI für den bisherigen manuellen Draftpfad veröffentlicht nicht zusätzlich.

Der getrennte Go-Publisher erhält genau die CI-Artefakte und die drei Onlinekeys aus `DEVELOPMENT_TUF_KEYS`. Der Offline-Rootkey bleibt lokal. Erzeugt werden TUF-Metadaten und zehn digestbenannte Plattform-/Programmassets. Versionsnamen `dev-<CI-run_number>-<commit-prefix>` werden nie überschrieben. Erst ein vollständig hochgeladener Draft wird als privates Prerelease veröffentlicht. Bei Abbruch bleibt ein Draft/Tag zurück; statt denselben Zähler zu überschreiben einen neuen CI-Lauf starten.

Der Updater wählt die höchste Entwicklungssequenz, ignoriert Drafts und prüft TUF-Vertrauen, Ablauf, lokale Versionshistorie, Plattform, vollständigen Programmsatz und Hashes. Alle Programme melden beim begrenzten `--version`-Healthcheck denselben sauberen Git-Build. Es werden keine mitgelieferten Hooks oder Installationsskripte ausgeführt. Vor Aktivierung bleiben Downloads inert. Eine gültig signierte ausführbare Software ist trotzdem vertrauenswürdiger Herausgebercode; der Kanal ist nur für dedizierte Entwicklungsumgebungen gedacht.

## Schlüssel und erste Integration

Einmalige Initialisierung auf Linux/macOS mit dem lokal geprüften Go-Publisher:

```sh
go run ./cmd/urbackupos-release init --out local/development-update-keys
```

Der Zielordner muss neu sein; Dateien sind ausschließlich für den Eigentümer lesbar. `root-private.key` wird extern geschützt aufbewahrt und niemals hochgeladen. Nur die öffentliche `1.root.json` wird als `deploy/updates/development-root.json` versioniert. Nur `online-keys.key` wird als privates Repositorysecret `DEVELOPMENT_TUF_KEYS` eingerichtet. Keine Schlüssel in Chat, Terminalausgabe oder Supportlogs kopieren. Dateien mit `.key` und der gesamte `local/`-Ordner sind vom Repository ausgeschlossen. Der Ordner ist kein Ersatz für eine extern geschützte Offlinekopie.

Für diesen Branch wurde ein eigener Entwicklungsroot erzeugt; öffentlicher SHA256: `98b67a49742ef5dc13fa7df1dfe97c1f1c5ee9f5d74222fa79544341a3ade2b7`. Nicht bei jedem Build neu initialisieren. Ein anderer Root wird für einen bestehenden Installationsprefix abgelehnt. Native TUF-Rootrotation wird nicht durch Löschen des lokalen Caches ersetzt. Vollständige Keyrotation und Abbruch während Rotation erhalten vor Produktfreigabe eigene Nachweise.

Die erste Installation stammt aus dem vertrauenswürdig lokal gebauten/geprüften Programmsatz. Der Installer übernimmt niemals ungeprüft einen Root aus dem heruntergeladenen Release. Der öffentliche Root muss über diesen Bootstrap lokal bereitgestellt sein.

## Linux-Entwicklungsinstallation

Ein dediziertes Benutzerkonto verwenden; keine sudo-/Rootrechte. Zuerst Konfigurationsordner mit Modus 0700 anlegen, den vertrauenswürdigen öffentlichen Root dort ablegen und [update.example.json](../../deploy/updates/update.example.json) anpassen. Die Beispielkonfiguration ist absichtlich deaktiviert; Pfade müssen absolut sein. Konfiguration und GitHub-Tokenfile erhalten 0600. Für die VM einen eigenen auf dieses Repository begrenzten GitHub-Lesezugang mit `Contents: read` verwenden; keine breite Entwickler-Schreibidentität kopieren. Token nicht in Argumente/URLs schreiben. Alternativ ist `GH_TOKEN` nur für einen expliziten lokalen Einmallauf möglich; Healthchecks erben es nicht.

Erst nach Veröffentlichung des ersten signierten main-Releases den lokalen Bootstrap-Updater starten:

```sh
./.build/dist/urbackupos-update-linux-amd64 sync --config /home/USER/.config/urbackupos-dev/update.json
```

Der Installationsprefix wird als eigenes privates Verzeichnis initialisiert. Bestehende fremde Verzeichnisse und symlinkbasierte Marker werden abgelehnt. `current` zeigt atomar auf den gesamten verifizierten Programmsatz; `previous` hält den Vorgänger. Für weitere Läufe den Updater unter `current/` verwenden, damit auch die Updatersoftware selbst aus demselben Release stammt.

Nach erfolgreichem manuellem Bootstrap die [Service-](../../deploy/updates/urbackupos-development-update.service) und [Timervorlage](../../deploy/updates/urbackupos-development-update.timer) unter `~/.config/systemd/user/` installieren. Die Vorlage setzt den Standardprefix `~/.local/share/urbackupos-dev` voraus und wird nicht automatisch vom Go-Programm installiert. Danach:

```sh
systemctl --user daemon-reload
systemctl --user enable --now urbackupos-development-update.timer
systemctl --user list-timers urbackupos-development-update.timer
journalctl --user -u urbackupos-development-update.service -n 30
```

Prüfung alle 15 Minuten plus bis zu 60 Sekunden zufällige Verzögerung; kein ständig laufender Updaterprozess. Die Vorlage begrenzt Laufzeit, RAM, CPU und Prozesse. Systemd-User-Sandbox und cgroup-Delegation müssen auf dem Host tatsächlich funktionieren; keine Schutzoption bei Fehlern still abschalten. Auf dem Rocky-Laborhost wurde Linger bereits gesondert bestätigt, der konkrete Updatertimer ist damit noch nicht getestet oder aktiviert.

## Fehler und Rückfall

Fehlender/falscher Schlüssel, abgelaufene Metadaten, nicht erreichbares GitHub, unvollständige Veröffentlichung, falsche Plattform, beschädigte Programme oder fehlgeschlagener Healthcheck ersetzen die aktive Installation nicht. Eine zweite Instanz scheitert am nativen Lock; Prozessende gibt diesen automatisch frei. Ein Abbruch hinterlässt gegebenenfalls einen inaktiven Stagingordner. Das geflushte `activation.json` verbindet beide Zeigeränderungen: Der aktuelle Zeiger entscheidet beim Wiederanlauf, ob der alte Rückfall wiederherzustellen oder der neue Vorgänger beizubehalten ist. Ein unbekannter Ausgang blockiert und erhält das Journal. Ein Fehler beim finalen Flush kann bereits hinter der Commitgrenze liegen; dann wird kein Erfolg behauptet, sondern der tatsächliche Zeiger abgeglichen.

```sh
/home/USER/.local/share/urbackupos-dev/current/urbackupos-update rollback --config /home/USER/.config/urbackupos-dev/update.json
```

Der lokale Rückfall benötigt kein GitHub und setzt keine TUF-Metadaten zurück. Er prüft die erhaltenen Dateien und deren Buildidentität erneut. Bei diesen zustandslosen Entwicklungsprogrammen gibt es noch keine Datenbank-/Repositorymigration. Ein späterer Dienst-/Datenrückfall darf daraus nicht ungeprüft abgeleitet werden.

Nach erfolgreicher Aktivierung werden nur erkannte inaktive eigene Programmkopien bereinigt: aktuelle, vorherige und eine zusätzliche Kopie bleiben erhalten. Unbekannte/beschädigte Einträge bleiben stehen und ergeben `cleanup_pending=true`. Ab 32 Einträgen wird weitere Vorbereitung blockiert. Vor manueller Bereinigung Timer stoppen, aktuellen/vorherigen Zeiger und Herkunft prüfen; niemals Backupverzeichnisse oder den TUF-Cache pauschal löschen.

Windows: gemeinsame TUF-Verifikation und Cross-Build vorhanden, native Aktivierung/ACL- und Installerprüfung noch nicht freigegeben. macOS: nativer CLI-Pfad; automatische launchd-Integration folgt separat. Produktive Appliance-/Agentenupdates mit Drain, SQLite-Sicherung und kompatiblen Migrationen bleiben ein eigener Ausbau desselben Go-Kerns.

## Tatsächlicher Nachweisstand

Lokale synthetische TUF-/Aktivierungs-/Rückfall-/Lock-/Pfad-/Redirecttests und Race Detector bestanden. Tatsächlich gebaute native macOS-Go-Programme wurden vollständig aktiviert und mit dem installierten Updater offline zurückgesetzt; falsche Buildidentität wurde abgelehnt. `make check fuzz dist` und Workflow-Lint bestanden; zehn Programme für fünf Plattformen gebaut. Der unabhängige Review fand zwei wichtige Fehler, die mit Regressionen bestätigt und behoben wurden: unbekannter Zusatzinhalt vor Bereinigung und verlorener Rückfallzeiger bei gescheiterter Aktivierung. Das Aktivierungsjournal wurde vor/nach Commit und bei unbekanntem Ausgang geprüft. Kein physischer Stromausfallnachweis.

Advisoryprüfung: keine betroffenen aufgerufenen Symbole oder importierten Pakete. Die neu eingeführte indirekte Crypto-Abhängigkeit wurde anhand der echten Scanbefunde auf `golang.org/x/crypto v0.56.0` korrigiert. Der verbleibende Modulhinweis [GO-2026-5932](https://pkg.go.dev/vuln/GO-2026-5932) betrifft das dort enthaltene ungewartete OpenPGP-Paket, das nach `go list -deps ./...` nicht in unseren Programmen liegt; zusätzliche CI-Sperre verhindert dessen Einführung. Das ist keine pauschale Aussage, die gesamte Modulquelle sei frei von Hinweisen.

Der endgültige GitHub-CI-Lauf wird vor Übergabe ergänzt. Der main-Publisher und der Rocky-Timer sind noch nicht aktiviert; kein Produktionsupdate- oder Backup-/Restorenachweis. Die automatische Freigabeprüfung hat das Einrichten von `DEVELOPMENT_TUF_KEYS` abgelehnt, weil die ausdrückliche Zustimmung zur Übertragung dieser drei privaten Onlinekeys und ihrer dauerhaften Speicherung als Repositorysecret fehlt. Kein Secret hochgeladen; Offline-Rootkey unverändert ausschließlich lokal. Code, öffentlicher Root und PR sind davon unabhängig prüfbar.
