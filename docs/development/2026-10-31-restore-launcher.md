# Tatsächlicher gepinnter Restorelauncher

31. Oktober 2026, #17/#14 mit #15. [Entscheidung und Sicherheitsprüfung](../architecture/2026-10-31-restore-launcher.md). REQ-ARCH-002, REQ-RESTORE-001/002, REQ-JOB-001; SEC-006/010/011/012/016/019/020/021. Echte lokale Prozessintegration, keine vollständige Restorejob-/Produktfreigabe.

## Was tatsächlich läuft

Das eigene Go-Programm `urbackupos-source-exec` hat neben dem bisherigen Backupaufruf einen ausdrücklich getrennten festen `restore-owned`-/`--restore-worker`-Pfad. Der Name bleibt historisch; es entsteht kein weiterer Server oder Controller. Supervisor, Descriptorvertrag, private Prozessbelege und Watchdog werden gemeinsam verwendet. Die eigentliche Backup-/Restoreengine bleibt die versioniert integrierte externe restic-Engine.

Der begrenzte private Restoreplan bindet Instanz, tatsächliche Execution-/Job-/Policymetadaten, Source/Repository, Lease, explizite ursprüngliche Startfrist, Intent-/Zielprofil-/Zielidentität sowie Config-/Snapshotcipherdigests. Er enthält weder Passwort noch freien Befehl. Quelle ist ein literaler Snapshotroot; das Original muss für den Prozess nicht vorhanden sein. Erstes Profil ausschließlich Linux/amd64 und vollständige Auswahl `.`. Andere Auswahl wird verweigert; die bestehende v1-Auswahlanforderung bleibt offen. Kein Agentprotokoll oder Netzwerkrequest erhält durch den privaten Datentyp Restoreberechtigung.

Supervisor und Worker prüfen Zielidentität und tatsächliche Repositorybytes an gehaltenen FDs. Der Worker erhält ausschließlich die festen privaten Namespaceattribute, prüft die erwartete Eltern-PID und SIGKILL bei Elternverlust und betritt vor Landlock die geprüfte Restoreansicht. Das erneute Lesen des Host-Eltern-Executables aus der neuen User-Namespace scheiterte erwartungsgemäß an der Linux-proc/ptrace-Grenze. Deshalb bestätigt der gepinnte Supervisor sich vor Clone selbst und bindet die Eltern-PID im privaten Frame. Keine Lockerung dieser Namespacegrenze und kein Hostansichts-Fallback. Source-Worker behalten ihre bisherige zusätzliche Eltern-Executableprüfung.

Repository/Engine werden read-only gebunden; nur das exakt geprüfte Locks-Kind bleibt beschreibbar. Zielbox/Scratch sind getrennt und noexec; temporäre Namespace-Capabilities verschwinden vollständig. Keine vollständige procfs-/Hostrootansicht. Der reale PIDnamespace bleibt für native Lockprüfung erhalten. Engine erbt Passwortpipe und kooperativen Scratchguard, niemals den privaten Supervisor-Receiptwriter. Feste Engineargumente verwenden `--verify --overwrite never`. Erfolgscode und Prozessbeleg allein bestätigen keinen Restorejob.

Source und Restore teilen zusätzlich den begrenzten Heartbeatwriter in `processwatch`; jeweilige Owner bestätigen unverändert jede aktuelle Executionbindung vor Metadatenemission. Der Server bekommt keinen öffentlichen Restorestart und die gemeinsame Adapter-Claimscope bleibt in diesem Block ausschließlich backup.

## Tatsächliche Prüfungen

Rocky10 **192.168.1.119**, Go 1.27.3 / Linux/amd64, nur neue private synthetische Fixtures. Keine Produktionsdaten, Hostgeräte, Hostmount-/Energie-/Cloud-/Kostenaktionen. Separate Labor-VM **192.168.1.173** weiterhin ohne Zugang und ohne neuen Ausführungsnachweis.

- Tatsächliches gepinntes Produktprogramm, Supervisor → Restoreworker → private User-/Mount-/Netzwerkansicht → restic → privater Prozessbeleg: **269 identische Manifesteinträge** ohne Originalquelle. SHA256/Größe/Typ/Modus/mtime/user-xattr/Symlink und zusätzlich echte Hardlinkidentität geprüft. Repositorymanifest bleibt gleich; voller nativer `check --read-data` gesund. Keine Simulation und kein bloßer Testhelper für den Produktprozess.
- Tatsächliche Negativfälle: falsche Zielidentität, Config-/Snapshotcipherdigest, bestehendes Ziel, abgelaufene Startfrist, falsches Passwort, Receipt-/stdout-Alias. Ein direkt im Hostnamespace aufgerufener Restoreworker bleibt ohne View/Nativeexec/Receipt und ohne Zielmutation. Originale und Repository bleiben erhalten. Negative Prozessbelege unterscheiden tatsächlich nicht gestarteten Worker vom gestarteten abgelehnten Worker; fehlender Beleg bleibt unbekannt.
- Tatsächliche gestartete gepinnte Restoreengine mit pidfd bestätigt angehalten, vier Capsets=0/NoNewPrivs=1, getrennte User-/Mount-/Netzwerkansichten und unveränderter PIDnamespace. Scratchguard vorhanden, privater Receiptwriter in keinem Enginedescriptor. EOF bzw. Leaseablauf beendet den konkreten Worker mit bestätigtem Wait/GroupQuiet; Ziel bleibt vorhanden. Das Ende des Startfensters beendet den bereits laufenden Restore nicht. Erst danach normales stale-only `unlock`, niemals Force-/Remove-all-Flag; Repositorymanifest und vollständiger Check gesund. Der Stop liegt nach publiziertem Lock; daraus wird keine bestimmte Menge bereits restaurierter Teilbytes abgeleitet.
- Eine anfängliche Stopprobe erwischte gelegentlich die noch temporäre native Lockpublikation. Konkrete `locks/<digest>-tmp-…`-Reste wurden im Diagnosevergleich belegt. Die Probe verlangt jetzt einen vollständig publizierten kanonischen Lockcipherfile, statt beliebige Einträge als Lockbeweis zu zählen; funktionaler RED/GREEN-Nachweis und drei Wiederholungen bestanden. Solche temporären Reste werden nicht still gelöscht oder als Ruhe akzeptiert: zusätzliche Regression bestätigt die bereits bestehende Produktinventursperre. Die genaue Wiederanlauf-/Bereinigungsqualifikation dieses Zwischenzustands bleibt offen.
- Parser-/Modus-/Frist-/Bindenegativen und fehlende explizite Startfrist geprüft. Feed verweigert fehlende/fremde/abgelaufene aktuelle Beobachtung vor dem ersten Byte. Native-Profiltests sind ausdrücklich Linux/amd64; andere Launcherplattformen bleiben gesperrt.

Go/Vet/Paket-Race und Windows/amd64-/macOS/arm64-Crossbuilds bestanden. Crossbuilds sind keine weitere native Plattformfreigabe. Dependencygraph enthält weiterhin weder State/Vault/PKI/Aussteller/age noch Zielregistry/-owner. Keine neuen Fremdmodule, keine State-/Backupformatänderung.

Die vollständige native Racematrix mit dem finalen unten gepinnten Raceprogramm bestand terminal in **413,625 Sekunden**. Neue Produkt-Restorefälle: voller 269-Einträge-Restore 5,75 s, acht Negativfälle zusammen 34,79 s, tatsächliche EOF-/Lease-/Startfenster-/Namespace-/Guard-/Belegstopproben zusammen 14,74 s. Alle bisherigen Source-/Runner-/Vault-/Server-/Gateway-/Migration-/Recovery-/Zielboxfälle bestanden ebenfalls. Keine Produktcodeänderung nach Bau des so qualifizierten finalen Programms.

Gepinnte neue Entwicklungsartefakte aus c3218d7+dirty, keine signierten Releaseartefakte:

| Build | SHA256 |
| --- | --- |
| Gemeinsamer Backup-/Restorelauncher, CGO=0 | `5fcb5cf2945b0981d5fd6fac70a69bfe70f382825180db6b2baf2b87e89ac589` |
| Gemeinsamer Backup-/Restorelauncher, Race | `8925a85de659a5cfe2d7fb236034a4101b31d89a71b0dec6fa4ccf2734f3f449` |

## Offener Produktanschluss

Dieser Block qualifiziert den tatsächlichen Restoreprozess, nicht den vollständigen dauerhaften Restorejob. Als Nächstes müssen aktueller gemeinsamer Claim/Vault, echte Zielbox und privates Prozess-/Ergebnisjournal an genau diesen Launcher angeschlossen und anschließend unabhängig bestätigter Inhalt/Pflichtmetadaten atomar abgeschlossen werden. Target-/Prozessinventur vor Wiederanlauf, öffentliche Punkt-/Ziel-/Auswahlvorschau und UI/API bleiben offen. Bestehende Targetjournale fencen weiter; keine Umgehung durch den neuen Prozessaufruf.

Weitere Pflichtgates: source-unabhängige Runtimewiederöffnung, vollständige literale Auswahl, fremde numerische Eigentümer/ACLs, Plattform-/NAS-/Medien-/Hardware-/Recovery-/Energie-/Dauermatrix und unabhängiger Sicherheits-/Betriebsreview. Die bekannten Source-Metadaten-/UDPgrenzen sind durch den eigenen Restoremodus nicht gelöst. #17/#14/#15 und v1 bleiben offen. Aktuelle CI wird nach Push separat geprüft; bisherige Läufe wurden wegen Konto-/Ausgabenlimit vor Ausführung abgewiesen.

## Bereinigte Evidenz

[Go-Gesamttests](evidence/2026-10-31-restore-launcher-go.txt), [betroffene Pakete unter Race](evidence/2026-10-31-restore-launcher-race.txt), [vollständige finale native Racematrix](evidence/2026-10-31-restore-launcher-full-native-race.txt).
