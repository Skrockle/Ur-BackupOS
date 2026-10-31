# Gemeinsamer nativer Launcherwatchdog

31. Oktober 2026, #15/#17 mit #14. [Entscheidung und Sicherheitsbewertung](../architecture/2026-10-31-shared-launcher-watchdog.md). REQ-ARCH-002, REQ-JOB-001, REQ-RESTORE-001; SEC-006/010/012/016/020/021. Notwendiger gemeinsamer Prozessbaustein für den Restoreanschluss, keine Restorejob-/Produktfreigabe.

## Änderung

`processwatch` besitzt die begrenzten Kontrollframes, strikte Heartbeat-/Sequenz-/Execution-/Leaseprüfung, privaten Prozessbelege und die gemeinsame Überwachung eines bereits vom nativen Launcher konstruierten Kindes. Der Source-Launcher verwendet diesen Monitor tatsächlich; sein eigener bisheriger Wait-/Timer-/Abbruchloop entfällt. Keine zweite Jobsteuerung und keine State-/Vault-/PKI-/age-Abhängigkeit. Der tatsächliche Launcher behält Erstellung und Prüfung der gepinnten Kommandos, privaten Descriptorrollen, Startfrist und Workeransicht. Der aufrufende Thread bleibt bis Wait gebunden.

Maximum, Lease und Heartbeat bleiben an monotone lokale Fristen gebunden. Verlängerte Lease verändert weder Maximalzeit noch Startfrist. Erst erfolgreicher Start löst die feste Übertragung des Workerplans aus. Genau ein Wait und tatsächliche Prozessgruppenruhe werden für Quieszenz benötigt; Abbruch bleibt auf vier Sekunden begrenzt, unbekanntes Ende bleibt ohne Quieszenz. Kindstartfehler bleibt konservativ ohne bestätigte Ruhe. Ungültige Limits, unqualifizierte Prozessgruppenkonstruktion und bereits abgelaufene Fristen erreichen keinen Kindstart. Eigene neue Prozessgruppe, unverbrauchtes Kommando und die native Cancelanbindung sind verpflichtend; unterstützte Plattform wird vor Start geprüft. Ein funktionaler RED/GREEN-Test schützt diese Konstruktion zusätzlich. Ein privater Beleg ist weiterhin kein unabhängiger Backendabschluss.

Source-Plan-/Heartbeat-/Receiptformat und FDrollen bleiben erhalten; Decoderwrapper übersetzen weiterhin in den bisherigen Sourcefehler. Keine zusätzliche Netzwerk-/Secret-/Startautorität. Der neue Framer prüft die tatsächliche Länge jeder Zeile ausdrücklich: Ein funktionaler RED/GREEN-Test zeigte, dass Scanner mit größerem Anfangspuffer einen kleineren Maximalwert allein nicht erzwingt. Übergroße Frames werden jetzt als Fehler zugestellt.

## Prüfungen

Rocky10 **192.168.1.119**, Go 1.27.3 / Linux/amd64, nur neue private synthetische Fixtures. Separate VM **192.168.1.173** bleibt ohne Zugang/Ausführungsnachweis; keine Produktionsdaten, Hostgeräte, Hostmount-/Energie-/Cloud-/Kostenaktionen.

- Bestehende Source-Plan-/Feed-/Heartbeat-/Startfrist-/Receiptfälle bestehen mit den gemeinsamen Typen und Decodern.
- Neue gemeinsame Tests prüfen falsche Execution/Sequenz, Lease-Rücklauf/Überlänge/Ablauf, Sequenzlimit, genaue Framegrenze und Limits, die vor Start verweigert werden.
- Tatsächliche separate native Go-Testkinder prüfen normalen Exit, EOF, Leaseablauf und ungültigen Heartbeat mit echtem Wait/GroupQuiet. Keine simulierte Quieszenz aus einem Exitcode.
- Neu gebauter gepinnter Source-Launcher: tatsächliche native restic-Streams mit EOF/Heartbeat-/Lease-/Maximumverlust, gültigem Weiterleben, Controller-/Supervisorverlust, falscher Execution, zusätzlichem Descriptor und ungültigem Plan bestanden; privater Receiptwriter fehlt im gestoppten nativen Engineprozess, bestätigtes Ende und bounded Beleg geprüft. Gezielter Vorläuferlauf **37,347 Sekunden**, vor der abschließenden zusätzlichen Prozessgruppen-Konstruktionsprüfung; der finale gepinnte Build wird in der Gesamtmatrix geprüft.
- Go-Gesamttests, Vet, betroffene Pakete unter Race und Windows/amd64-/macOS/arm64-Crossbuilds bestanden. Crossbuilds sind keine Plattform-/Restorefreigabe. Dependencygraph bestätigt weiterhin keine Controller-/Vault-/Aussteller-/age-/Zielregistryabhängigkeit des Launchers. Keine neuen Fremdmodule.

Die vollständige native Racematrix mit dem finalen oben gepinnten Source-Racelauncher bestand terminal in **358,318 Sekunden**, einschließlich der echten Source-/Watchdog-/Receipt-/Startfenster-/Runner-/Server-/Vault-/Restore-/Zielbox-/Neustartfälle. Alle Produktänderungen dieses Blocks sind in diesem finalen Launcher enthalten. Keine öffentliche Restoreausführung oder v1-Freigabe daraus.

Neue Entwicklungsartefakte aus 5f88148+dirty, keine signierten Releaseartefakte:

| Build | SHA256 |
| --- | --- |
| Source-Launcher, CGO=0 | `09c4e721ece23b818a7e0fc035beb296d2e668bc5f1fef84da73fed4aaaf4a41` |
| Source-Launcher, Race | `43d378e3f4cb9fbcc271c4f7842d5a7b84f360b187b37f371872fa65e04a997b` |

## Offene Arbeit

Der produktive Restorelauncher mit privater Restoreansicht, aktuellem Claim-/Zielbox-/Vault-/Guardanschluss, vollständiger Prozess-/Targetinventur, unabhängigem dauerhaftem Restoreabschluss und UI/API fehlt noch. Source-unabhängige Runtimewiederöffnung und die bekannten Source-Metadaten-/UDPgrenzen bleiben offen. Dieser gemeinsame Monitor schließt weder #15/#17 noch v1. Plattform-/NAS-/Medien-/Hardware-/Recovery-/Energie-/unabhängige Sicherheits-/Betriebsgates bleiben erhalten. Aktuelle CI wird nach Push gesondert geprüft; bisherige Läufe sind vor Ausführung durch Konto-/Ausgabenlimit gesperrt.

## Bereinigte Evidenz

[Go-Gesamttests](evidence/2026-10-31-processwatch-go.txt), [gemeinsame/source Pakete unter Race](evidence/2026-10-31-processwatch-race.txt), [vollständige finale native Racematrix](evidence/2026-10-31-processwatch-full-native-race.txt).
