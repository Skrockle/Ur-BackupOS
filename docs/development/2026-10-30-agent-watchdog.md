# Agent-Watchdog und realer Backupabbruch

AP05/#15 mit AP03/#13 und AP04/#14; REQ-CLIENT-001/002, SEC-006/011/017/018. Implementierung und Prüfungen auf **Rocky10 192.168.1.119**, nicht auf Labor-VM 192.168.1.173. [Sicherheitsentscheidung](../architecture/2026-10-30-agent-watchdog.md).

`agentclient.Client.Watch` verwendet den bestehenden strikten Offers-Decoder und die vorhandene verschlüsselte Offline-PKI/mTLS-Verbindung. Vor Rückgabe bestätigt ein neuer Request die vollständige Auftragsbindung. Danach wird jede Sekunde erneut geprüft. Der Kontext endet bei fehlendem/fremdem Angebot, rückläufiger Lease, Transport-/Zertifikatsfehler, Client.Close oder Elternabbruch. Höchstens acht aktive Monitore pro Client; freigegebene Slots werden auch bei fehlgeschlagenem Start zurückgegeben.

Ein unabhängiger lokaler Timer begrenzt die Lease während blockierter RPCs. Wirezeit wird einmal in eine monotone lokale Frist umgewandelt; identische Antworten setzen sie nicht zurück. Nur die Differenz einer späteren bestätigten Lease verlängert sie. Eine zusätzliche feste Höchstdauer von maximal sieben Tagen bleibt unverändert. Beendete Monitore werden nicht wiederbelebt. Keine Claimverlängerung, Secretfreigabe, Ressourcensperrenlösung oder Erfolgsmeldung durch den Watchdog.

## Prüffälle

Unit-/Raceprüfungen: blockierter Poll über Leasefrist, fehlende/ausgetauschte Angebote, sämtliche Bindungsfelder, rückläufige Lease, Transportfehler, akzeptierte spätere Lease, unveränderliche lokale Gesamtdauer, initiale Ablehnung, Freigabe genau eines Slots und kein Polling nach Ende. Echter mTLS-Clienttest prüft acht Monitore, Abweisung des neunten ohne Netzwerkrequest, Elternabbruch und Client.Close.

Der bestehende tatsächliche Serverintegrationstest verwendet verschlüsselte PKI, dauerhafte Aufnahme und dieselben Produktklassen. Bereits laufende Watches stoppen nach Rotation bzw. Widerruf. Eine anschließende `InspectClaim`-Prüfung bestätigt unveränderte Controllerownership und vorhandene Ressourcensperren.

## Echter nativer Fehler-/Restoreversuch

`TestNativeAgentWatchdogStopsUncommittedStream` startet mit explizitem Labor-Opt-in die fixierte restic-0.19.1-ubos.1-Engine und neue synthetische Ressourcen. Zuerst vollständige Sicherung mit unabhängig bestätigtem Snapshot. Danach ein nativer stdin-Backupstream, dessen Eingabepipe offen bleibt. Natives Repositorylock und konkurrierendes `check` mit Exit 11 bestätigen die tatsächlich laufende Operation. Ein echter TLS-Testendpunkt mit verschlüsselter Agenten-PKI wechselt auf HTTP 503; der öffentliche Produktwatchdog erkennt den Fehler und bricht den Kontext ab.

Die vorhandene native Prozessgruppensteuerung beendet den Stream. `Wait` und `GroupQuiet` müssen bestätigt sein, bevor das Labor seine eigenen verwaisten Locks mit normalem stale-only `unlock` entfernt. **Kein automatisches produktives unlock.** Snapshotanzahl bleibt unverändert; vollständiges `check --read-data` und Restore des vorherigen Punktes nach Umbenennen der Originalquelle bestehen mit Manifestvergleich. Ein unbekannter/abgebrochener Lauf wird nicht zum erfolgreichen Jobabschluss umgedeutet.

Der TLS-Endpunkt dieses nativen Versuchs liefert nur kontrollierte Offers/503-Antworten; die Engine schreibt in ein neues lokales Testrepository. Dies ist kein durchgängiger produktiver Netzwerkagent mit Secret-/Dispatch-/Quellhelperfreigabe. Dessen Serverwiderruf wird getrennt im tatsächlichen Serverintegrationstest geprüft. Bestehende native mTLS-/Gateway-/Vault-/Receiptprüfungen bleiben weitere Nachweise.

## Offene Freigaben

Ausgeführte Abschlussprüfungen mit Go 1.27.3: `go vet ./...`, `go test ./...` und vollständiges `go test -race ./...` bestanden. [Racepaketnachweis](evidence/2026-10-30-agent-watch-race.txt). Mit beiden fixierten nativen Engineprofilen und ausdrücklichem Labor-Opt-in zusätzlich die gesamte native Matrix unter Race-Detector bestanden (139,429 s), einschließlich neuer Watchdogprüfung und unveränderter Vault-/Receipt-/mTLS-/Append-only-/Quoten-/Restorefälle. [Vollständiger nativer Nachweis](evidence/2026-10-30-agent-watch-native.txt). Windows/amd64- und Darwin/arm64-Cross-Builds bestanden; keine entsprechende Plattformlaufzeitbehauptung.

GitHub-CI des Vorgängerstands `22ffa78`, [Lauf 41037308591](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41037308591), anhand der Checkannotation geprüft: vor Ausführung durch fehlgeschlagene Kontozahlung/Ausgabenlimit abgewiesen. Keine Änderung von Abrechnung oder Limits und kein neuer CI-Erfolg daraus.

Unabhängiger Quellhelper vor Freeze/Snapshot einschließlich Sessioninvalidierung, Helper-/Hostneustart und tatsächlichem Thaw bleibt offen. Ein Kontextabbruch allein beweist weder Thaw noch Prozessende. Der native Produktionspfad muss denselben Prozessgruppen-/Wait-/Reconciliationvertrag verwenden. Sichere rekursive Quellauswahl und Ausschlusssemantik, Mount-/Snapshotidentität, konkrete Secretübergabe und unabhängiger Backendabschluss fehlen weiterhin. AP03/AP04/AP05, reale VM-/Plattform-/Hardwarematrix und v1 bleiben offen.
