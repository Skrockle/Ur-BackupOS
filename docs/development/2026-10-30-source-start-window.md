# Startfenster im privaten Linux-Quelllauncher

Entwicklung zu AP05 #15 und Jobpools #28, mit AP04 #14; REQ-JOB-003, REQ-CLIENT-001/002, SEC-006/011/012/020/021. Rocky10 192.168.1.119, Linux/amd64, Go 1.27.3; keine Ausführung auf der separaten Labor-VM 192.168.1.173.

## Änderung und Integration

Der bestehende private `sourceexec.Plan` trägt optional `StartBefore`. Eine vorhandene Frist muss im unterstützten Kalender liegen und bei Annahme offen sein; Gleichheit gilt als geschlossen. `Feed` gibt bei abgelaufenem Fenster kein Planbyte aus. Supervisor und Worker prüfen die Frist erneut vor ihrem Prozessstart, der Worker nach Descriptorprüfung und Landlock unmittelbar vor restic-exec. Diese Prüfung erlaubt weder Claim noch Secret-/Helperzugriff.

Nach initialer Annahme wird zusätzlich eine monotone lokale Frist festgehalten. Der Supervisor übergibt dem Worker einen strikt decodierten privaten Frame mit dem ursprünglichen Plan und einem Ablaufwert auf derselben Kernel-Zeitbasis CLOCK_MONOTONIC. Der Worker prüft auch diesen Wert. Ein Uhrenrücksprung zwischen beiden Stufen darf keine Startzeit zurückgeben. Der Frame ist auf Planmaximum plus 1024 Bytes begrenzt und enthält keine Secrets. Die bestehende FD-/Parent-/Binärpinprüfung gilt weiter.

Ein rechtzeitig gestartetes Backup darf nach Fensterende weiterlaufen; die bestehende Lease-, Heartbeat- und Gesamtlaufzeitüberwachung bleibt verantwortlich. Eine Startablehnung erzeugt keinen autorisierten NotStarted-/Unlockbeleg und keinen erfolgreichen Jobstatus. Die [Sicherheitsentscheidung](../architecture/2026-10-30-source-launcher.md) enthält die Grenzen.

## Reale und synthetische Nachweise

Neue Tests vor Implementierung zunächst rot (fehlende Plan-/Fristfunktionen), danach grün. Kalender-, Gleichheits-, Nullfrist- und spätere Startprüfung sowie gemeinsame Kernel-Frist geprüft. `Feed` verwirft einen vergangenen Startplan ohne Ausgabebytes und schließt die Pipe.

Gezielter nativer Lauf mit normalem Entwicklungslauncher bestanden (16,762 Sekunden):

- Vorhandener echter Root-/Ausschluss-/Snapshot-/Restore-/read-data-Check unverändert bestanden.
- Vergangenes Startfenster bei offener Kontrollpipe abgelehnt; kein Snapshot und keine verbliebenen Repositorylocks. Damit wird das Ergebnis nicht durch einen EOF-Abbruch erklärt.
- Echten restic-Prozess mit Appendlock innerhalb des dreisekündigen Startfensters beobachtet, nur den eigenen Prozess über pidfd gestoppt, unter laufenden Heartbeats über Fensterende gehalten und fortgesetzt. Nativer Abschluss und unabhängig erneut gelesenes Snapshotinventar mit Quell-/Pfadbindung bestätigt. Dies ist ein Prozess-/Startfensternachweis, keine Pool-/Remoteproduktautorisierung.

Ein erster Testlauf benutzte im positiven neuen Fall versehentlich den Inventarhelper des anderen Laborprofils (erwarteter Hostname native-lab statt source). Diese Testbindung wurde korrigiert; die native Exit-/Summaryprüfung war bereits erfolgreich. Der obige Wiederholungslauf prüft ausdrücklich die richtige Quellidentität.

Go-Gesamttests, Vet und Windows/amd64-/macOS/arm64-Crossbuilds bestanden. Go-Gesamtraceprüfung und vollständige native Race-Wiederholungsmatrix bestanden; letzterer Lauf 229,027 Sekunden einschließlich Backup/Restore, nativer Inventur, Controller-/Adapterneustart, Vaultgrant, mTLS, Landlock, Lease-/Heartbeat-/Prozessverlust und strikter FDprüfung. Crossbuilds sind keine Plattformlaufzeitfreigabe. Launcher-Abhängigkeiten geprüft: kein State-, Vault-, age- oder Ausstellercode.

Entwicklungsartefakte außerhalb des Repositories, beide von 74849fa+dirty, nicht signiert und nicht zur Installation freigegeben:

| Profil | SHA256 |
| --- | --- |
| source-exec-window-dev, CGO=0 | `620f3d129007f2a5e32dd6d04ca91c959ea601cd611071525d558a8810082232` |
| source-exec-window-race | `81871120b63958559d00cb6764aefe6d33c35cd04cb921a69862e9ae7a7ec0f3` |

Verwendet werden die unveränderten fixierten Engineprofile aus [deploy/backends](../../deploy/backends/README.md). Lokale Protokolle: `work/qualification-logs/2026-10-30-source-start-window-{native,go,race,full-native-race}.txt`. Synthetische Daten, keine Hostgeräte, Produktionsquellen, Energie- oder Kostenänderungen.

## Nächste Integrationsgrenze und offene Freigaben

Die heutige `Claim.StartBefore` liegt nur im zurückgegebenen Claim; das allgemeine Scannen eines dauerhaften Claims stellt sie nicht wieder her. Deshalb ist die Startfrist in diesem Block bewusst noch kein AgentOffer-/Secretgrantfeld. Vor dem Remoteanschluss muss die tatsächlich zugelassene Frist dauerhaft pro Ausführungsidentität gebunden werden, einschließlich expliziter Migration, unverändertem Abgleich alter aktiver Ausführungen und ohne Umdeutung unbekannter alter Fristen in neue Startrechte. Erst danach können Offer, Watch, Secretpayload und privater Launcherplan dieselbe unveränderliche Startgrenze verwenden. Der [vorgeschlagene nächste Arbeitsvertrag](../superpowers/plans/2026-10-30-durable-start-window.md) hält diese Migrations- und Integrationsfälle fest; er ist noch keine Implementierung.

Getrennt offen bleiben die gemeinsame konkrete Agent-/Sourceowner-Ausführung, unabhängige native Abschluss-/Quieszenzbelege, Remote-Uhr-/Mountqualifikation, Plattform-/Hardware-/Betriebs-/Sicherheitsabnahmen und die separate Labor-VM. AP05/AP04/AP18 und v1 werden durch diesen Teilblock nicht abgeschlossen. Keine Produktaktivierung und kein Schemawechsel.

CI des Vorgängercommits 74849fa: Lauf 41113063500 ist terminal fehlgeschlagen, ohne ausgeführte Schritte; Ubuntu-Check 124260130099 nennt fehlgeschlagene Kontozahlungen/Ausgabenlimit, macOS wurde abgebrochen. Keine Abrechnungseinstellung geändert. Neuer Commitlauf wird gesondert nachgewiesen.

## Deskriptorbefund und präzisierte Messgrenze

Der erste vollständige native Racelauf endete nach 223,586 Sekunden mit einem Fehler in extra-descriptor: Der Inhalts-FD war bei einer Procfs-Stichprobe sichtbar. Dieser fehlgeschlagene Lauf bleibt als `full-native-race-first-failed.txt` erhalten. Drei gezielte Wiederholungen mit unverändertem Launcher und ursprünglicher Messung reproduzierten den Befund nicht; das ist allein kein Entlastungsbeweis.

Die Testmessung sendete SIGSTOP über pidfd, wartete aber nicht auf dessen tatsächliche Zustellung. Sie bestätigt nun vor der unverändert strengen FDprüfung den gestoppten Zustand T, denselben Elternprozess und dieselbe gepinnte Engine. Fehlende Stoppbestätigung führt zum Testfehler. Fünf Wiederholungen mit dieser stärkeren Messgrenze und noch unverändertem Launcher bestanden (27,878 Sekunden). Der [Linux-6.12-Kernelquelltext](https://raw.githubusercontent.com/torvalds/linux/v6.12/fs/exec.c) setzt die neue exe-Zuordnung vor do_close_on_exec. Ein unbestätigter Stopp kann deshalb eine Übergangsbeobachtung zulassen; das ist eine mögliche Erklärung des ursprünglichen Befunds, keine nachträglich bewiesene Einzelursache.

Zusätzlich wurde die produktive FDbegrenzung vorgezogen: Unbekannte geerbte FDs werden schon im Supervisor close-on-exec markiert und dürfen somit nicht einmal an das private Workerprogramm weitergereicht werden. Die bestehende abschließende FDbegrenzung vor restic bleibt erhalten. Dieser Schutz und die synchronisierte Messung wurden gemeinsam in der vollständigen Matrix erneut geprüft (229,027 Sekunden, bestanden); keine Abschwächung der Whitelist und kein Erfolg aus wiederholtem Starten bis zum ersten grünen Lauf.

## Versionierte Prüfprotokolle

Zu [Code 2eab428](https://github.com/Skrockle/Ur-BackupOS/commit/2eab4289b4448d45ce8039feb9e0b4b5ab3f1a6c) sind die geprüften synthetischen Ausgaben zusätzlich im Repository verfügbar: [gezielter nativer Lauf](evidence/2026-10-30-source-start-window-native.txt), [Go-Gesamtrace](evidence/2026-10-30-source-start-window-race.txt), [vollständige native Racematrix](evidence/2026-10-30-source-start-window-full-native-race.txt), [erster fehlgeschlagener Lauf](evidence/2026-10-30-source-start-window-full-native-race-first-failed.txt), [drei Wiederholungen vor bestätigtem Stopp](evidence/2026-10-30-source-start-window-descriptor-repro.txt) und [fünf Wiederholungen mit bestätigtem Stopp vor zusätzlicher Supervisorbegrenzung](evidence/2026-10-30-source-start-window-descriptor-confirmed-stop.txt). Dies sind Rocky10-Entwicklungsnachweise; keine separate VM-, unabhängige Sicherheits- oder Releaseabnahme. Die oben angegebenen Launcher wurden vor Commit als 74849fa+dirty gebaut; keine nachträgliche Behauptung eines signierten 2eab428-Releaseartefakts.

## Nachfolgender Stand: dauerhafte Admission

[Schema 10 und Angebotsformat 2](2026-10-30-durable-start-window.md) ergänzen die dauerhafte konkrete Startfrist, explizite Migration aus 1–9 und isolierte alte Recoveryarchive. Angebote, Watchdog, verschlüsselter Secretpayload und privater Launcherplan binden denselben Wert. Format-1-Statusbeobachtungen bleiben erhalten. Die zuvor beschriebene flüchtige Claimfrist ist damit im gemeinsamen Store behoben; konkrete Remoteausführung und Betriebsfreigabe bleiben offen. Die oben genannten Commit-/Teststände bleiben historische Nachweise.
