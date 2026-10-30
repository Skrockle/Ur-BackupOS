# Nativer Backup-Pfad im gemeinsamen Runner

Stand 30. Oktober 2026, AP04/#14 mit AP03/#13 und AP08/#17. Entwicklungsprofil, keine Produktfreigabe. Rocky10 (192.168.1.119), nicht die separate Labor-VM 192.168.1.173.

## Implementierter Umfang

`internal/restic` implementiert den gemeinsamen `jobs.Adapter` für bestehende lokale restic-0.19.1-Repositories unter Linux/amd64. Die Engine ist per SHA256 fixiert und wird über einen geprüften, gehaltenen Dateideskriptor gestartet. Repository-UUID und verschlüsselte config werden geprüft. Der gemeinsame Vault prüft Claim, Scope, Version und Audit, bevor das Passwort durch einen anonymen Pipe-Deskriptor übergeben wird. Kein Passwort in Argumenten, Umgebung oder Klartextdateien; bereinigte typisierte Fehler.

Der Runner erneuert kurze Claims während längerer Operationen. Token, Epoche, Ausführung, unveränderliche Jobbindung und alle Ressourcenlocks werden transaktional geprüft; abgelaufene Claims leben nicht wieder auf. Die Gesamtfrist ist separat begrenzt. Verlängerungsfehler cancelt den nativen Prozesskontext; unbekannter Abschluss hält die Locks. Unterstützte Pläne/Operationen werden als endliche interne Fähigkeiten angegeben. Noch nicht unterstützte Restore-/Archivjobs bleiben ohne Attemptverbrauch wartend und weiterhin in der Energiebeobachtung sichtbar.

Ein Backup gilt erst mit vollständiger nativer Summary, erneut gelesenem passendem Snapshot und dauerhaftem geschütztem Resultbundle als abgeschlossen. Exit 3 kann einen partiellen Snapshot erzeugen: Er bleibt als abgelehntes Artefakt sichtbar und wird niemals zum gesunden Wiederherstellungspunkt. Fortschrittsmeldungen werden mit begrenzten Zeilen gestreamt und verworfen; nur die finale Summary wird gehalten. Mehrstündige Jobs sammeln dadurch keine unbeschränkten Ausgabelogs an.

Ein vom nativen Kind geerbter exklusiver Laufzeitguard verhindert einen zweiten Executor auch nach Verlust des Elternprozesses. Regulärer Abbruch killt die eigene Prozessgruppe, bestätigt Wait und prüft die tatsächliche Gruppenquieszenz. Native Locks werden nie automatisch entfernt. Startinventur vergleicht alle geschützten Belege mit Store und verschlüsselten nativen Snapshotdateien, bevor ein Secret freigegeben wird. Alte Controllerkopien, fremde Punkte und fehlende Belege sperren den Pfad.

Das erste Profil verlangt private, getrennte Verzeichnisse, maximal 32 feste Bindungen und je eine Policy pro Quelle/Repository. Es provisioniert weder Repository noch Schlüssel und registriert sich noch nicht im Server. Öffentliche Jobstart-/Restorebedienung, Netzwerk-/Append-only-Profil, produktive Trennung und weitere Plattformen bleiben offene Arbeit. `backup_ready` bleibt unverändert gesperrt.

## Reproduzierbare Prüfung

Normale Go-Tests benötigen keine native Engine. Tatsächliche Engineausführung erfolgt ausschließlich im expliziten isolierten Labor:

```bash
URBACKUPOS_NATIVE_RESTIC_BIN=/absoluter/gepruefter/pfad/restic \
URBACKUPOS_NATIVE_LAB_PARENT=/absoluter/privater/laborpfad \
go test ./internal/nativelab -run '^TestNativeAdapter' -v -count=1 -timeout=10m
```

Die Engine muss exakt dem im Adapter dokumentierten Herstellerdigest entsprechen. Der gemeinsame vorhandene Lab-Owner prüft das Opt-in, erzeugt ausschließlich synthetische Daten und entfernt nur seine eigenen Testverzeichnisse. Kein Home-Backup und keine Hostgeräte.

Geprüfte Szenarien: gemeinsamer Store/Vault/Runner mit Zweitsekunden-Lease und echtem Restorevergleich von 264 Manifesteinträgen bei entzogener Originalquelle; drei partielle native Versuche ohne gesunden Punkt; Neustart zwischen nativem Commit und Controllerabschluss ohne Doppelbackup; zurückgespielte Controllerkopie; fremder Snapshot; fehlender Resultbeleg; falsche native UUID; unbekannte Binärdatei; Quellpfadüberlappung mit State/Vault. Der Restorevergleich nutzt hier weiterhin den nativen Laboraufruf, noch keine produktive Restore-API.

Einzelmatrix ohne Race: alle Szenarien bestanden, 88,736 Sekunden. Anschließend vollständige kombinierte Prüfung `go test -race -count=1 ./...` mit beiden ausdrücklichen Native-Opt-ins bestanden: native Tests 109,228 Sekunden, State 52,269 Sekunden; alle übrigen Pakete ebenfalls erfolgreich. [Ungekürzte bereinigte Paketresultate](evidence/2026-10-30-native-race-rocky10.txt). Zusätzlich normale Gesamt-Go-Tests, `go vet ./...`, Format-/Diffprüfung und Cross-Builds aller Pakete für Windows/amd64 sowie macOS/arm64 geprüft. Cross-Builds sind keine native Ausführungsfreigabe dieser Plattformen.

## Lokales Race-Werkzeug

Der bisher fehlende C-Compiler wurde als unprivilegiertes lokales Entwicklungswerkzeug ergänzt: offizielles Zig 0.17.0, Archiv-SHA256 `1cbe9df9f27e6b78d14ccbca43b6703a404ef79ef1c463de901d7f088d4e2026`, gegen den Herstellerindex geprüft. Go 1.27.3 verwendet `CC='/absoluter/pfad/zig cc' CGO_ENABLED=1` für den Race-Detector. Keine Änderung von Systempaketen oder produktiven Laufzeitabhängigkeiten.

GitHub Actions ist weiterhin wegen der dokumentierten Konto-/Ausgabenlimit-Abweisung vor Jobstart offen; lokaler Race-Nachweis ersetzt keine gestartete CI oder reale VM-/Plattformabnahme. VM-Zugang, rest-server/mTLS/Append-only, vollständige native Restorebedienung, Ausfall-/Hardware-/Sicherheitsabnahmen bleiben v1-Gates.

## Mehrere Adapter unter gemeinsamer Admission

Der [Routerblock vom 30. Oktober](2026-10-30-adapter-routing.md) ergänzt eine einmalige globale Recoverybarriere und eindeutige Policyzuordnung im vorhandenen Runner. Zwei native Adapter mit gemeinsamer State-/Vaultinstanz, echten isolierten Restores und Controller-/Adapterneustart geprüft. Remoteagenten sind dadurch noch nicht als Abschlussowner angebunden; kein Paket-/Releaseabschluss.

## Lokaler Quellprozess am selben Runner

Der [Source-Ownerblock vom 30./31. Oktober](2026-10-30-source-runner-owner.md) verbindet den unprivilegierten Quelllauncher optional mit dem vorhandenen Adapter, Vault, geschütztem Journal und gemeinsamer Jobsteuerung. Ein privater Supervisorbeleg bestätigt nur lokale Prozessquieszenz; Commit bleibt beim unabhängigen nativen Inventar-/Journalowner. Fehlender Beleg fencet den Adapter und stoppt den Runner nach persistiertem Unknown. Native Backup-/Restore-/Wiederanlauf-/Teilfehlerproben bestanden; kein Remoteagent-/Paket-/v1-Abschluss.
