# AP02: Dauerhafte Auftragssteuerung

[Arbeitspaket #12](https://github.com/Skrockle/Ur-BackupOS/issues/12), [Arbeitsplan](../superpowers/plans/2026-10-26-persistent-jobs.md), [Sicherheitsentscheidung](../architecture/2026-10-26-persistent-jobs.md). Stand: 27. Oktober 2026. Implementierte interne Orchestrierung mit echter SQLite und synthetischen Backendtests; keine reale Backup-/Restorefreigabe.

Fortschreibung: [AP03 / Schema 3](2026-10-27-managed-identities.md) ergänzt persistente Identitäten. Die folgenden Schema-2-Angaben beschreiben die AP02-Abnahmestufe; neue Bestände verwenden jetzt Schema 3, ältere benötigen den ausdrücklichen Migrationsbefehl.

## Dauerhafter Ablauf

`state.Enqueue` nimmt `backup` (Standard), `archive`, `restore` und `prune` an. Gleiche ID mit gleicher Policy/Typ/Ziel ist idempotent, auch bei vollem Jobbestand oder bereits abgeschlossenem Job. Eine andere Bedeutung derselben ID wird abgewiesen. Archive benötigen eine vorhandene zweite Ziel-ID, die sich vom Primärziel unterscheidet. Es gibt keine neuen HTTP-Schreibrechte oder freien Befehls-/Pfadparameter.

`ClaimNext` speichert Versuch, zufällige Ausführungs-ID, Claimtoken, Controller-Epoche, Lease und exklusive Ressourcenlocks atomar. Quelle und alle beteiligten Repositories bleiben geschützt; unabhängige Jobs dürfen parallel laufen. Neue Restores erhalten Vorrang, bereits belegte Ressourcen werden nicht verdrängt. Höchstens acht Claims und drei Ausführungsversuche; sichere Wiederholungen warten eine beziehungsweise zwei Sekunden. 4096 Jobs und 64 tägliche Zeitpläne sind feste Grenzen; ein voller Katalog blockiert zusätzliche Aufträge. Automatische Historienbereinigung ist hier nicht implementiert.

Leaseablauf oder Neustart setzt aktive Ausführungen auf `reconciling` und entzieht alte Claims, ohne Ressourcenlocks zu entfernen. Ein neuer Claim darf diesen Versuch nur inspizieren. Unbekannte Ergebnisse werden frühestens nach fünf Sekunden erneut inspiziert. Ein bestätigter Commit wird erst bei bestätigter Quieszenz erfolgreich; seine Referenz bleibt auch vorher persistent. Widersprechende Abwesenheitsmeldungen oder andere Commitreferenzen blockieren. Erfolg und endgültiges Scheitern behalten die letzte Ausführungs-ID; Erfolg zusätzlich die Backendreferenz. Frühere sicher abwesende Versuche hinterlassen keinen behaupteten Sicherungspunkt.

Nur der vertrauenswürdige interne Adapter darf `Outcome` erzeugen. Das ist keine Agenten-/HTTP-Berichtsschnittstelle. Die spätere native Umsetzung muss Identität, dauerhaften Abschluss und Ende aller Nebenwirkungen selbst nachweisen. Fehlende Locks, verwaiste Ausführungszeilen oder manipulierte Zustände blockieren `Open` unverändert; es gibt keine automatische Reparatur.

## Runner, Planung und lokale Freigabe

`internal/jobs.Runner` verlangt beim Start über `Adapter.Recover` eine vollständige Inventarisierung aller betroffenen Backends/Quelloperationen. Operationen, die einer alten Controllerkopie fehlen, müssen diesen Abgleich blockieren. Vor jedem neuen Versuch wird erneut inspiziert, danach ausgeführt und nochmals inspiziert. Ein erfolgreicher Prozessreturn bestätigt keinen Sicherungspunkt. Unbekannte Ergebnisse führen nicht zur Wiederholung. Ein Runner kann einmal starten und besitzt 1–8 feste Worker und einen separaten Planungstakt.

Die aktuelle interne Adapterfrist ist zwischen einer Millisekunde (Tests) und neun Minuten einstellbar; Claims gelten eine Sekunde länger, maximal zehn Minuten. Das ist noch kein Laufzeitprofil für große Sicherungen. AP04 muss länger laufende Engines mit qualifizierter Leaseverlängerung und Prozessbeendigung anbinden, bevor produktive Jobs aktiviert werden. Ignorierte Cancellation belegt den Worker weiter. Es werden keine Ersatzgoroutinen pro Timeout gestartet. Unbestätigter Shutdown wird gemeldet, Locks bleiben erhalten; ein solcher Runner wird nicht wiederverwendet.

Zeitpläne sind unveränderliche tägliche Policies mit expliziter IANA-Zone und eingebetteten Go-Zeitzonendaten als Fallback. `Local`, freie Pfade und ungültige Zonen sind ausgeschlossen. Die erste passende Minute der doppelten Herbststunde zählt. Eine fehlende Frühjahrsminute wird zur nächsten vorhandenen lokalen Minute desselben Tags nachgeholt. Pro Planungslauf wird nur der letzte fällige Kalendertag nachgeholt. Die Suche ist auf drei Tage begrenzt und berücksichtigt damit auch einen ausgelassenen ganzen Tag. Tagesmarke und deterministische Job-ID werden zusammen gespeichert. Neustart, zweite Herbststunde und Uhrrollback erzeugen keinen zweiten Tagesauftrag. Bei voller Queue rückt die Tagesmarke nicht vor.

`jobs.Hold` ist eine lokale Watchdoggrundlage mit höchstens 30 Sekunden Haltefrist. Reguläres Ende, Kontextverlust und Fristablauf lösen denselben einmaligen Freigabecallback mit eigenem Kontext aus. Fehler und unbeendete Freigabe bleiben sichtbar. Ein realer Helper muss unabhängig vom Controller laufen, die Quellsitzung atomar invalidieren und damit auch verspätetes Freeze verhindern. Der Callback muss idempotent und zeitlich begrenzt sein. Die Tests frieren kein System ein und belegen keine Freigabe nach Verlust des Helperprozesses. Native Pflichten bleiben AP05/AP11/AP13.

## Schema 1 ausdrücklich migrieren

Neue `state-init`-Bestände verwenden Schema 2. Vorhandenes Schema 1 wird beim normalen Serverstart abgelehnt. Bei beendetem Server, mit explizit gewählten privaten Testpfaden:

```sh
.build/urbackupos-server state-migrate \
  --dir /absolute/private/existing-state \
  --backup /absolute/private/new-before-migration
```

Das neue Backupverzeichnis muss außerhalb des Zustandsverzeichnisses liegen. Der Prozesslock verhindert die Migration eines parallel geöffneten Controllers. Erst nach nativer, geprüfter und geflushter Onlinekopie werden `job_runs`, `job_locks`, `schedules`, Legacy-Jobübernahme und Versionsmarke gemeinsam geschrieben und vor Commit geprüft. Quellen/Ziele/Policies und wartende Jobs bleiben erhalten. Wiederholte Migration, bestehendes Backupziel und unbekannte Schemata werden abgewiesen. Ein Fehler hinter einer Commit-/Flushgrenze ist kein bestätigter Erfolg; den Bestand prüfen statt blind erneut schreiben.

Schema-1-Binaries lehnen Schema 2 ab. Die Vorherkopie bleibt eigenständig in Schema 1 erhalten und wird nicht automatisch zurückkopiert. Ein alter Steuerstand verlangt vollständigen Backendabgleich. Die private Metadatenkopie ersetzt weder ein verschlüsseltes Recoverybundle noch einen unabhängigen Datenträger.

Der Server meldet unter `object_counts.job_states` ausschließlich Summen der fünf Zustände, keine Kennungen, Ressourcen oder Tokens. Ein produktiver Runner ist noch nicht im Server registriert; `/readyz` bleibt 503 und `backup_ready=false`. Periodische Selbstsicherung, native Adapter, Berechtigungen, Datenpunkt-/Abhängigkeitsparameter und Retentionregeln folgen in ihren Arbeitspaketen.

## Nachweise und offene Freigaben

REQ-JOB-001/002, REQ-NET-002; SEC-012/013/017/020. Lokal: Go 1.27.3, Linux amd64; `gofmt`, `go test -count=1 ./...`, `go vet ./...` und `git diff --check` bestanden. Neue APIs zunächst durch fehlschlagende Tests nachgewiesen; CLI-/Status- und Commitreferenzregressionen jeweils funktional RED → GREEN beobachtet.

| Nachweis | Tatsächliche Testumgebung |
| --- | --- |
| Idempotenz, Epochen, Leases, drei Versuche, Priorität, volle Queue und alle 16 Typkombinationen | Echter temporärer SQLite-Store; synthetische IDs und interne Outcomes. |
| Fehlende/manipulierte Locks und Ausführungen | Eigene Testdatenbank; Öffnung ohne Reparatur abgewiesen. |
| Übergang und Locks gemeinsam oder gar nicht | Injizierter SQLite-Transaktionsabbruch bei Claim und Abschluss. |
| Vor/nach Backendcommit und nach lokalem Abschluss | Separater Testprozess mit abruptem `os.Exit`, echter SQLite und synthetischer geflushter Quittungsdatei; kein Stromausfall. |
| Migration, Legacykopie, DDL-/Backfill-Rollback und Wiederaufnahme | Echte SQLite inklusive abrupt verlorenem Migrationsprozess vor Commit. |
| Keine Wiederholung bekannter Commits, Blockierung bei fehlendem Inventar/Unbekannt | Gemeinsamer Runner, synthetischer Adapter; reale Enginequalifikation bleibt AP04. |
| Zwei parallele Worker, unkooperativer Callback, begrenzter Shutdown | Zwölf unabhängige synthetische Aufträge bzw. absichtlich blockierter Testadapter. |
| DST, Uhrrollback, Neustart und atomare Tagesmarken | Europe/Berlin 2026; persistente Tagesmarken, volle Queue. |
| Lokale Freigabe bei Deadline/Abbruch/Ende sowie Fehler | Kurze synthetische Callbacks; keine reale Konsistenzaktion. |

Auf der VM fehlen C-Compiler/CGO; lokales `go test -race` wird abgewiesen. [CI 40474422393](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40474422393) für exakt [fae85af](https://github.com/Skrockle/Ur-BackupOS/commit/fae85af849945a55940326437e35b9dfdc123a82) hat alle acht Jobs bestanden: native Tests/Vet auf Linux/Windows/macOS, Race auf Linux/macOS, Format/Fuzz, Advisoryscan, Builds, Gate und bestehender Entwicklungspublisher. Windows-Statebetrieb bleibt unqualifiziert und wird in State-Integrationstests übersprungen. Native restic-/Helper-/Restore-, XFS-/Stromausfall- und unabhängige Sicherheitsabnahmen folgen AP04/AP05/AP20/AP21. Diese Grenzen bleiben Produktfreigabesperren.
