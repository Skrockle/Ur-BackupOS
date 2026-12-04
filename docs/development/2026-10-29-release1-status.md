# Release 1: tatsächlicher Stand und Laborlücke

> **Hinweis (4. Dezember 2026):** Diese Seite ist ein Zwischenstand vom 31. Oktober 2026 und nennt die damaligen GitHub-Archivnummern (#13–#37). Den aktuellen Stand führt die [Roadmap #71](https://github.com/Skrockle/Ur-BackupOS/issues/71); inzwischen sind unter anderem AP03, AP04, AP07 und AP08 auf Entwicklungs-/VM-Stufe abgenommen. Die neuen Nummern stehen in der [Issue-Zuordnung](2026-12-03-github-issue-mapping.md).

Stand 31. Oktober 2026. Einstieg damals: [Roadmap #37](https://github.com/Skrockle/Ur-BackupOS/issues/37), heute [#71](https://github.com/Skrockle/Ur-BackupOS/issues/71). v1 ist **kein Releasekandidat**. Zwei Grundlagenpakete (#11/#12) sind auf ihrer dokumentierten Orchestrierungsstufe abgenommen; die übrigen 20 v1-Pakete haben offene Abnahmen. Daraus lässt sich kein seriöser Prozentfortschritt oder Releasetermin ableiten.

## Was implementiert ist

Gemeinsame Go-Codebasis, persistenter State/Claims/Locks/Scheduler, Rollen und Zertifikatsbindungen, Vault/Recovery und unabhängiger Auditdienst, signierter Entwicklungsupdater für den bisherigen Entwicklungssatz. Go-Webverwaltung für tatsächliche Metadaten/Identitäten/Pläne/Jobpools auf Deutsch/Englisch und Dark/Light/System. Lesende Energieplanung und lastabhängige Jobpoolsteuerung. Das sind reale Grundlagen und Bedienabläufe; sie ersetzen keinen durchgängigen produktiven Sicherungs-/Restorepfad.

Aktueller lokaler Anschluss: Der [privat provisionierte Serverjobowner](2026-10-31-managed-local-jobs.md) führt über denselben Store/Vault/Runner geschützte Source-Backups bis zum unabhängig bestätigten Commit aus. Echter mTLS-Jobstatus, kontrolliertes Dienstende, Fencing ohne gültigen Prozessbeleg und isolierter Restore aller 264 Testeinträge sind auf Rocky10 geprüft. Öffentlicher Remoteagent, vollständige Provisionierung und Wiederherstellungsbedienung bleiben offen.

Der neue [Restore-Prozessbaustein](2026-10-31-restore-process-boundary.md) prüft eine eigene User-/Mount-/Netzwerkansicht mit read-only Backupdaten/Metadaten, normalem nativem Locks-Unterverzeichnis und isoliertem noexec-Ziel. Darauf baut inzwischen der [tatsächliche gepinnte Produkt-Restorelauncher](2026-10-31-restore-launcher.md) auf; der vollständige dauerhafte Restorejobowner bleibt offen. Die Prüfung hat zugleich die Grenzen der bisherigen Source-Landlockschicht konkretisiert: keine allgemeine Metadaten- oder UDP-Isolation daraus behaupten; vor Plattform-/Betriebsfreigabe ebenfalls schließen. Gesamter v1-Umfang und unabhängige Freigabegates bleiben unverändert.

[Dauerhafte Restoreabsichten und private Zielprofile](2026-10-31-durable-restore-intents.md) ergänzen inzwischen Schema 11: frische Rollen-/Objektprüfung, Pointjob/-referenz, opake Zielbindung, literale Auswahl, atomarer Job/Intent/Audit und gemeinsame Destinationsperre. Explizite Migration 1–10 und isolierte alte Recoveryarchive geprüft. Echte native Punktbindung/Neustart und unabhängiger Readback sind nachgewiesen; der Restorejob bleibt vor Anschluss des ausführenden Owners korrekt queued/attempt 0. Keine öffentliche Restoreausführung oder native Pointqualifikation allein aus dieser Absicht.

## Was für v1 noch fehlt

| Bereich | Fehlende Umsetzung bzw. Abnahme | Pakete |
| --- | --- | --- |
| Backupkern | Native produktive restic-/rest-server-Adapter, eigener Repository-/Schlüsselkontext pro Quelle, Append-only-Clientrechte, sicherer Backendabgleich, produktive Qualifikation langer Jobs und Prozess-/Fehlerbehandlung; lokales Entwicklungsprofil mit erneuerbaren Leases und geschützten Belegen implementiert | #14, Restumfang #13 |
| Wiederherstellung | Durchgängige Auswahl/Vorschau/Rechte/Restorebedienung, Quelltyp-/Metadaten-/Funktionsnachweise, unabhängige Wiederherstellung der Appliance samt Schlüsselkontext | #17, #30 |
| Quellen/Clients | Vollständig integrierte und qualifizierte Linux-/Windows-Dateiclients, VSS und Windows-Metadaten, QNAP QTS/QuTS hero samt QPKG, Unraid/VMs, Docker/Anwendungen und Datenbanken/PITR | #15/#16/#20–#23 |
| Speicher/Archive | Geräteinventar und sichere Einrichtung von RAID6/LUKS/LVM/XFS, USB-Medienidentität/Rotation und eigenständige Rettung, S3-Anbindung/Rechte/Restore | #24–#26 |
| Retention | Native geschützte Bereinigung mit Abhängigkeiten, Schutzfristen, laufenden Restore-/Archivjobs und fehlgeschlagenen Kopien | #18 |
| Produktbedienung | Tatsächliche Agentanbindung, Dateiauswahl, Backend-/Credentialkonfiguration, Backup/Restore/Archive/Updates vollständig in derselben UI | #19 |
| Betrieb/Sicherheit | Reale Host-/Unixrechte-/Verschlüsselungstrennung, Infrastrukturzertifikate/Rotation, unabhängiger Sicherheitsreview, reale Fachmetriken und Alarm-/Ausfalltests | #13/#27 |
| Energie/Netz/Leistung | Sichere Hostnetzänderungen/Rückfall, echte Last-/Leerlaufmessungen, atomarer Schlafkoordinator, Wake-/Entsperr-/Wiederanlaufnachweise und vergleichbare W/Wh-Messung | #28 |
| Installation/Release | Reproduzierbares Appliancepaket/-image, vollständige signierte Produktupdates inklusive kompatibler Migration und Rückfall, Betriebs-/Rettungsdokumentation | #29/#31 |
| Gesamtabnahme | Restore- und Ausfallmatrix, Platzmangel, beschädigte Medien, Netz-/Stromausfall, Dauerbetrieb und Sicherheitsabnahme für die freizugebenden Kombinationen | #32 |

QNAP bleibt v1-Pflicht. Proxmox kommt nach v1 ausschließlich als Clientteil, kein PBS-Server. macOS-Client folgt ebenfalls später. Modell-/Buildunterstützung ist keine Clientfreigabe.

## Zwei getrennte Maschinen, zwei getrennte Nachweise

**Rocky10 (192.168.1.119):** hier läuft der Checkout. Hier wurden die jüngsten Go-/Browser-/Migrations-/Recoverytests sowie jetzt der native restic-Vorlauf ausgeführt. Die Testserver sind bedarfsgesteuerte synthetische TLS-Fixtures und werden nach Tests beendet. Es wurde keine dauerhaft installierte produktive Appliance als vorhanden behauptet. `/proc/pressure/io` fehlt hier; automatische Poolstarts bleiben ohne vollständige Lastmessung gesperrt.

**Separate Labor-VM 192.168.1.173:** früherer [Bootstrap-/Monitoringnachweis](../superpowers/plans/2026-10-25-m0b-bootstrap-progress.md) belegt SSH-Benutzer `backupdev`, eingeschränkten Entwicklungszugang vom damaligen Rechner 192.168.1.129, rootless Podman-Smoke und mTLS-Node-Exporter. Er belegt keine neue Sicherung oder Restoreprüfung. Der alte private Schlüssel/SSH-Profilpfad ist auf dem jetzt verbundenen Rocky10 nicht vorhanden; der Agent besitzt keine Identität. Die VM antwortet auf SSH; ihr ED25519-Fingerprint stimmt mit dem früher dokumentierten SHA256:h2RNLZ7mbR1nO3Ma0T9xco3j0vK/m1NEw0DcLXsy97c überein. Authentifizierung ohne passenden Schlüssel scheitert. Eine Browser-/VNC-Verbindung steht diesem Arbeitsplatz nicht zur Verfügung. Der Nutzer hat aktuell ebenfalls keinen VM-Konsolenzugriff.

Die Zugangslücke ist ein Übergabefehler zwischen früherem Bootstrap und jetzigem Arbeitsplatz. Kein Passwort wurde damals als verfügbar dokumentiert. Benutzer/Einrichtung nicht erneut raten, keine Hostkey-/SSH-Schutzprüfung abschalten und keine erneuten Benutzerfragen nach der eigenen Einrichtung. Ein neu erzeugter lokaler Schlüssel ist nur vorbereitet, noch **nicht** auf der VM autorisiert. Wiederherstellung erfordert den bestehenden Zugang vom ursprünglichen Rechner oder einen vorhandenen authentifizierten VM-/Hypervisoradministrationsweg. Keine fremden Systeme zur Überbrückung durchsuchen oder Zugänge ausprobieren.

## Nachtrag vom 16. November: Zugang zur Test-Appliance

Der Nutzer hat den Zugang als `admin` zu 192.168.1.173 eingerichtet; der bisher dokumentierte Hostfingerprint wurde bestätigt. Ein neuer isolierter nativer Backup-/Restorevorlauf auf der VM ist bestanden: [Ergebnis und Grenzen](2026-11-16-appliance-native-restic.md). Die historischen Angaben zur früher fehlenden Authentifizierung unten beschreiben den damaligen Stand, nicht den heutigen Zugang. Die Probe verwendete die Home-Platte, nicht das Acht-Platten-Set; weitere Geräte-, S3- und Produktabnahmen bleiben offen.

## Neuer realer restic-Vorlauf auf Rocky10

[Native Laborentscheidung](../architecture/2026-10-29-native-restic-lab.md), ausführbarer Go-Test `internal/nativelab`, [maschinenlesbarer bereinigter Bericht](evidence/2026-10-29-restic-rocky10.json). Offizielles restic 0.19.1, GPG-Signatur und signierte Prüfsumme vor Ausführung geprüft; eigener Binärdigest fixiert. Der Nutzerauftrag autorisiert nur neue isolierte synthetische Testdaten, keine Sicherung von Home-/Produktionsdaten oder Hostgeräten.

| Lauf | Logische Bytes | Neue native Daten unkomprimiert | Native Daten gepackt | Zusätzliche Repositorydateibytes |
| --- | ---: | ---: | ---: | ---: |
| Erstbackup | 40257114 | 39977878 | 12594592 | 12596768 |
| Unveränderte Wiederholung | 40257114 | 0 | 0 | 478 |
| 512 KiB Teiländerung einer Datei | 40257114 | 3023833 | 3019737 | 3021061 |

262 Dateien, 264 Manifesteinträge einschließlich Verzeichnis/Symlink. Beide getrennten Restorepunkte bestehen nach Umbenennen/Entzug der Originalquelle den SHA256-/Größen-/Typ-/Rechte-/mtime-/user-xattr-/Hardlink-/Symlinkvergleich. Gemessene Restoreaufrufe ca. 0,79/0,84 Sekunden; vollständiger Testlauf 15,27 Sekunden. Datensatz frisch erzeugt und im Betriebssystemcache, keine allgemeine Platten-/NAS-Durchsatz- oder Wh-Qualifikation. Quellreads und Netzwerkbytes wurden nicht gemessen; lokale Repositorydateibytes sind keine Netzwerkbytes und keine physisch belegten Blockbytes.

Falscher Schlüssel (Exit 12, kein Klartextrestore), fehlendes Repository (10), unlesbare Quelldatei (3, partieller Snapshot niemals gesund), echtes natives Lock (exklusiver check gegen laufenden Append-Backup-Lock, Exit 11), abgebrochene native Prozessgruppe mit bestätigtem Wait und ohne zusätzlichen Snapshot, normales stale-only unlock nach eigener Prozessquieszenz, vollständiges check --read-data und Bitkorruption ausschließlich in einer neuen Repositorykopie geprüft. Gesunder Originalcheck bleibt erfolgreich. Keine forget-/prune-/repair-Operation, kein Aufweichen von Locks im produktiven Controller.

Kein produktiver Serveradapter dadurch freigeschaltet. rest-server/TLS/Append-only, vollständige ACLs/Eigentümer-/Plattformmatrix, volle/unerreichbare Netzwerkziele, LUKS, echte Strom-/Datenträgerausfälle und native Ausführung auf 192.168.1.173 bleiben offen.

## Gemeinsamer nativer Runner

Der [Entwicklungsnachweis vom 30. Oktober](2026-10-30-native-runner.md) ergänzt den CLI-Vorlauf: echter lokaler Adapter an Store/Vault/Runner, erneuerbare Claims, geschützte native Abschlussbelege, negative Neustart-/Rollback-/Teilfehlerfälle und erneut praktischer Restorevergleich. Noch keine Serverregistrierung oder öffentliche Restorebedienung; Netzwerk-/Append-only- und Plattformgates bleiben bestehen.

## Isolierter nativer Netzwerkpfad

[Gateway-/Lieferkettennachweis](2026-10-30-rest-gateway.md): echter mTLS-Backup-/Restorepfad vor privatem nativem rest-server, Scope-/Header-/Append-only-/Quoten-/Dienstverlusttests. Reproduzierbare aktualisierte Enginebuilds mit fixierten Modulprofilen ersetzen die zunächst geprüften Herstellerbinärdateien nach konkretem Schwachstellenscan. Der [interne tatsächliche Serveranschluss](2026-10-30-managed-native-server.md) nutzt inzwischen die dauerhafte Agenteneinladung/-aufnahme und den aktuellen Widerruf auf bestehenden Verbindungen; echte native Sicherung/Restore sind darüber geprüft. Öffentliche Konfiguration/Bedienung und produktive Agentauftrag-/Secret-/Commitsteuerung bleiben offen.

## Nächste nachvollziehbare Schritte

1. Bestehenden authentifizierten Laborzugang wieder verfügbar machen; vorbereitetes opt-in Testpaket auf **192.168.1.173** übertragen und denselben nativen Test dort ausführen. Bericht muss den tatsächlichen Host benennen. Bis dahin VM-Test offen lassen.
2. Den jetzt an die dauerhafte Serveridentität angeschlossenen rest-server-/mTLS-/Append-only-Pfad um Agentauftrag-/Secretübergabe und bestätigte gemeinsame Jobabschlüsse erweitern und qualifizieren. Keine Freigabe aus Exitcode allein.
3. Ersten vollständigen Quell-/Server-/Restoreablauf in derselben Produktbedienung liefern. Danach Quellplattformen, Archive und Ausfallmatrix darauf aufbauen.

AP03-Produktgates bleiben bestehen; eine sichere lokale Machbarkeitsprüfung zieht keine Freigabe vor. AP04/AP08 werden wegen dieses Teilergebnisses nicht geschlossen.

## Lokale Agentenquellprofile

[Lokale Quellprofile und nativer FD-Versuch](2026-10-30-source-profiles.md): private lokale Bindung und Roottauschprüfung einschließlich Wiederöffnung implementiert. Echter Versuch belegt sowohl die ungeeignete nackte Procfs-Linkquelle als auch den Restore einer festen Auswahl unter gehaltenem Verzeichnis. Rekursive Start-/Mount-/Snapshot-/Watchdogfreigaben bleiben offen; kein fertiger Agent daraus.

## CI-Stand

AP03/AP05: [Gebundene Vault-/Agentenübergabe](2026-10-30-agent-secret-grants.md) mit immutable privater Empfängerregistrierung, aktuellem Dispatch/Claim, atomarem Agent-/Jobaudit und vollständiger Kontextprüfung. Echte Grantpasswort-Pipe am Source-Launcher einschließlich Backup/Restore geprüft. Keine öffentliche Secret-/Startfreigabe oder erfundener gemeinsamer Jobcommit; Registrierungsprovisionierung/-recovery und die übrigen v1-Gates bleiben offen.

AP05: [Eigenständiger Quelllauncher mit Supervisor](2026-10-30-source-launcher.md) verbindet den vorhandenen Agent-Watchdog über eine begrenzte Steuerpipe mit gehaltenem Profilroot und gepinnter Engine. Ganze Rootauswahl/literale Ausschlüsse/Restore und unabhängige Fehlergrenzen werden am tatsächlichen Programm geprüft. Kein privilegierter Freeze-/Snapshothelper oder vollständiger produktiver Agent daraus; die v1-Gates bleiben offen.

AP05: [Kernelgrenze für native Quelldateizugriffe](2026-10-30-source-process-boundary.md) verbindet den privaten Profilowner über gehaltene Deskriptoren mit einer isoliert geprüften Landlock-/nativen Enginegrenze. Direkte fremde Datei, Zwischenlinkausbruch und Root-Ersatz werden im echten Backupversuch abgewiesen; gültiger Punkt praktisch restauriert. Kein ausgelieferter Helperdienst, Freeze-/Snapshot-/Mount- oder v1-Abschluss daraus.

AP05: [Agent-Watchdog und realer Backupabbruch](2026-10-30-agent-watchdog.md) ergänzen die lokale Lease-/Gesamtlaufzeitgrenze am bestehenden Go-mTLS-Client. Rotation/Widerruf stoppen aktive Beobachtungen, ohne Controllerlocks zu lösen. Isolierter nativer Streamabbruch nach Controllerfehler und Restore des vorherigen Sicherungspunktes geprüft. Unabhängiger Freeze-/Snapshothelper, native Produktionsintegration und restliche v1-Gates bleiben offen.

Die Jobpoolstände [ed3e948 / 40768839259](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40768839259) und [abb7690 / 40769670357](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40769670357) haben jeweils alle acht Jobs bestanden, einschließlich echter Linux-Browserprobe und Linux-/macOS-Race. Der spätere [geplante Lauf 40853728332](https://github.com/Skrockle/Ur-BackupOS/actions/runs/40853728332) wurde vor Ausführung wegen fehlgeschlagener Kontozahlungen bzw. Ausgabenlimit abgewiesen (GitHub-Checkannotation). Kein neuer Codefehler daraus belegt. Abrechnung/Ausgabenlimits wurden nicht verändert. Weitere Pushprüfungen werden bis zu einem belegten erfolgreichen Lauf ausdrücklich nicht als bestanden bezeichnet.

Native Restorepointprüfung am internen aktuellen Claim/Vault ergänzt: [Verhalten, echte native Prüfung und Grenzen](2026-10-31-restore-point-qualification.md). Beobachtung allein erzeugt weder Zielbox noch Restoreprozess oder Abschluss; #17/v1 bleiben offen.

Exklusive journalgebundene Restorezielbox am intern ausdrücklich gepinnten Adapterprofil ergänzt: [Verhalten und native Nachweise](2026-10-31-restore-target-box.md). Zielanlage ist noch kein Restoreprozess oder Abschluss. Vorhandene Zieljournale sperren bis zum vollständigen Prozess-/Ergebnisowner die Recoverybarriere; Standard/Serverprofil bleibt aus. Restore-only-Wiederöffnung ohne Quellprofil bleibt separat offen.

Gemeinsamer nativer Launcherwatchdog am tatsächlichen Source-Launcher angeschlossen: [Verhalten/Nachweise](2026-10-31-shared-launcher-watchdog.md). Erforderlicher gemeinsamer Baustein für den Restoreprozess, noch keine zusätzliche Restoreausführung oder Produktfreigabe.

Tatsächlicher Produkt-Restorelauncher mit Supervisor/Worker/private User-/Mount-/Netzwerkansicht und gemeinsamem Watchdog geprüft: [Verhalten, 269-Einträge-Restore ohne Originalquelle, acht Negativfälle, tatsächliche Stopproben und finale 413,625-s-Racematrix](2026-10-31-restore-launcher.md). Neuer Prozess ist noch kein atomar abgeschlossener Restorejob; aktueller Claim/Vault/Zielbox/Prozessjournal, unabhängiger Abschluss und UI/API bleiben die nächsten Anschlüsse. Keine zusätzliche Plattform- oder v1-Freigabe.

Der [tatsächliche Restoreprozess am gemeinsamen Claim-/Vault-/Point-/Zielowner](2026-10-31-managed-restore-process.md) ist inzwischen angeschlossen, mit dauerhaften Start-/Prozessfakten und bestätigtem Verlust-/Fencingpfad; finale native Racematrix 447,201 s. Der Job bleibt weiterhin ohne Erfolgsreferenz: unabhängiger Inhalts-/Pflichtmetadatenabschluss einschließlich konkret fehlender Rootattribute, danach Recovery/Runner/UI/API, sind noch offen. Kein v1-/Paketabschluss.

Der anschließende [Rootmetadatenowner](2026-10-31-restore-root-metadata.md) liest die tatsächlichen Attribute aus dem gesicherten Punkt und behandelt sie an der gehaltenen exklusiven Zielbox, mit dauerhafter Reservation/Prüfung und verweigerter Wiederholung unvollständiger Prüfungen. Neuer synthetischer nativer Restore ohne Original bestätigt 0755, mtime und User-xattr unter unverändertem SELinux; geschützte Attribute werden ausschließlich unverändert exakt verglichen. Kein vollständiger Kind-/Inhalts-/ACL-/Fremdownerabschluss oder Restorejobcommit daraus. Insgesamt 20 v1-Pakete einschließlich #17/#14 bleiben offen; Serverprofil bleibt aus.

Der [gemeinsame native Inhalts-/Kindmetadatenverifier](2026-10-31-restore-verification.md) ergänzt inzwischen den vollständigen Abgleich im ausdrücklich privaten lokalen Linuxprofil: tatsächliche native Metadaten und Datenstrom statt Originalquelle/Testmanifest, vollständige Zielinventur, Hardlinks, exakte Dateidaten und erforderliche Metadaten mit gebundenem Verifizierbeleg. Gleiche Größe/mtime verstecken keine Inhaltsänderung; zusätzliche/fehlende Dateien und Claimverlust während des tatsächlichen nativen Lesens ergeben keinen Erfolg. Jobcommit, globale Target-/Prozessrecovery, Source-unabhängige Wiederöffnung und Runner/UI/API bleiben die nächsten gemeinsamen Schritte. Voller v1-Umfang und alle 20 offenen Pakete bleiben unverändert; keine weitere Plattform-/Hardware-/Energie-/Betriebsfreigabe.

Die [Source-unabhängige Wiederöffnung](2026-10-31-source-independent-runtime.md) ist anschließend umgesetzt: gespeicherte private Beschreibung von lebender Quellfähigkeit getrennt, vorhandene SourceProcess-Runtime nach tatsächlichem Controllerende ohne Original erneut geöffnet und vollständiger Restore geprüft. Fehlende/Ersatz-/Symlinkquellen bekommen keine Backupbefugnis oder zusätzliche Secretausgabe; exakt zurückgekehrtes Original kann normal sichern. Bestehende Targetpräfixe behalten die Recoverybarriere. Dauerhafter Restore-Ergebnisowner/Jobcommit und vollständige Target-/Prozessrecovery sowie Runner/UI/API und alle restlichen v1-Gates bleiben offen.

Fortsetzung: [private Restoreziele im Runtimebinding](2026-10-31-restore-runtime-destinations.md) begrenzen die bestehende interne Targetadmission auf ausdrücklich gepinnte opake Bindings. Kein Abschluss der Ziel-/Ergebnisrecovery und keine neue Produktfreigabe; historische Präfixe bleiben gesperrt.

Fortsetzung: [dauerhafter Restoreabschluss und historische Zielprüfung](2026-10-31-restore-completion-recovery.md) binden tatsächliche Daten-/Metadatenprüfung, Abschlussbeleg, neue Reconciliationclaim und gemeinsamen atomaren Storeerfolg. Ganze Root ist das erste interne Profil; automatische Restore-Runnerarten, selektive/UI-/Betriebs-/Plattformfreigaben bleiben offen. Kein Abschluss von #17/#14/#15 oder v1 aus diesem Teilnachweis.

1. November: [CI wieder tatsächlich vollständig erfolgreich](2026-11-01-ci-private-fixtures.md), einschließlich Linux/macOS/Windows, Browser, Race, Update/Rollback und Entwicklungskanal. Frühere Abrechnungssperre blockiert den aktuellen Lauf nicht mehr. Der Ubuntu-Runner verweigert das positive Namespaceprofil durch bestätigtes AppArmor; der explizite Skip ist keine Restorequalifikation und ersetzt weder Rocky10-Nativtests noch den fehlenden Nachweis auf 192.168.1.173.

Fortsetzung: [gemeinsame Runner-Restorefähigkeiten](2026-11-01-restore-runner-capabilities.md) für exakt gepinnte Ziele und das erste Whole-Root-Profil. Ungeeignete Absichten bleiben ohne Versuch/Sperren wartend. V1-Selektions-/UI-/Betriebs-/Plattformgates bleiben offen.

Aktueller Runnerblock 25048f3: [CI 41290420119 vollständig erfolgreich](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41290420119), alle acht Jobs. Danach [nativer selektiver Vorlauf und authentifizierter Auswahlkatalog](2026-11-01-selective-restore-probe.md): literale Datei-/Ordnerauswahl, erforderliche Eltern, Teil-Hardlinks und fehlende Auswahl geprüft; gemeinsame Whole-Root-Verifikation unverändert integriert. Native Runner-/Reconciliation-/Auswahlprobe unter Race 70,797 s bestanden. Selektiver Inhaltsstrom und versionierter Launcheranschluss bleiben erforderlich; selektive automatische Jobs weiterhin deaktiviert. Keine zusätzliche Paket-/v1-Freigabe.

Anschließend [gemeinsamer begrenzter Auswahl-Inhaltsowner](2026-11-01-restore-selection-streams.md): typisierte Verzeichnis-TAR-/Datei-Rohdatenprüfung, exakter Gesamtfingerprint und ein Stream für 1.000 enthaltene Dateien geprüft. Tatsächlicher Whole-Root-/Reconciliationanschluss und separate Engineprobe unter Race 70,168 s bestanden. Versioniertes Helperprofil und selektiver Prozess-/Start-/Recovery-/Claimanschluss weiterhin offen; keine öffentliche Aktivierung oder weitere Paketabnahme.

Danach [privates Restoreplanformat 2 am separat gepinnten Helper](2026-11-01-restore-launcher-literal-v2.md): tatsächliche Teil-Auswahl ohne Original und Format-1-Kompatibilität, acht Ablehnungs- und zwei Stopproben unter Race 62,246 s bestanden. Controller bleibt Format 1/Whole-Root. Selektive Existenzprüfung vor Ziel-/Startadmission sowie Runtime-/Claim-/Abschluss-/Recoveryanschluss sind der nächste notwendige Block; kein v1-/Paketabschluss.

Vorbereitet ist jetzt zusätzlich der [gemeinsame endgültige Restoreablehnungspfad vor Start](2026-11-01-restore-prestart-rejection.md): belegte dauerhafte Ablehnung kann den ersten Versuch atomar auf fehlgeschlagen abschließen, statt endlos in die Queue zu deferieren. State-/Runner-/Rollback-/Neustartfälle unter Race bestanden. Noch kein nativer Sender; dauerhafter gebundener Ablehnungsbeleg und tatsächliche Native-/Recoveryqualifikation bleiben vor selektiver Aktivierung erforderlich.

Der vorherige Schritt [Schema 12 mit atomarem Ablehnungsledger](2026-11-01-rejection-evidence-ledger.md) erweiterte diese Stategrundlage um die feste Job-/Execution-/Belegdigestbindung und Unknown bei Operations-Timeout. Explizite Migration aus 1–11, isolierte Recoveryarchive 4–11 und Rollback-/Neustart-/Racefälle bestanden. Tatsächlicher Schema-12-Backup-/Whole-Root-Restore-/Reconciliationpfad plus separate Format-2-Helperprobe unter Race 69,055 s bestanden. Native Ablehnungsjournal-/Nichtstart-/Ledger-Recovery und komplette selektive Controllerintegration bleiben die Folgearbeit; keine weitere Paket-/v1-Freigabe.

Diese Folgearbeit ist inzwischen intern angebunden: [selektiver Restore am gemeinsamen Runner mit Vorlauf und Ablehnungsledger](2026-11-01-managed-literal-restore.md). Tatsächliche automatische Datei-/Ordner-/Leerordner-/Symlinkauswahl, Unicode/Globnamen und Teil-Hardlinks ohne Originalquelle geprüft; fehlende Auswahl endet im ersten Versuch ohne Box/Start, fremde/historische Absichten bleiben unberührt. Dauerhafter selektiver Abschluss und historische Reconciliation ohne erneuten Start sowie bidirektionale Ledger-/Journalinventur, Manipulation, verwaiste Präfixe und tatsächlicher Claimverlust am nativen Leser qualifiziert. Finale native Race-Matrix 381,396 s bestanden, einschließlich unveränderter Root-/Routerpfade. Standardserver bleibt aus, öffentliches UI/API, weitere Metadaten-/Plattform-/Ausfall-/Betriebsnachweise und unabhängige Abnahmen offen; kein Paket-/v1-Abschluss.

## 1. November: private Restoreprofile am Server

[Konfiguration, tatsächlicher mTLS-/Restore-/Wiederanlaufnachweis und Grenzen](2026-11-01-server-restore-profiles.md): gemeinsamer Serverjobowner restauriert selektiv ohne Originalquelle, 257 Einträge unabhängig verglichen; native Raceprüfung und tatsächliche Server-Recovery bestanden. Standard weiterhin Backup-only; kein öffentlicher Restoreanlage-/Vorschauablauf und keine v1-Freigabe. Letzter vorheriger Commit c33d904: CI 41325074765 erfolgreich. Labor-VM und übrige Releasegates bleiben offen.

## 1. November: gemeinsamer Restorevorschau-Owner

[Auswahl-/Vorschauowner und tatsächlicher integrierter Nachweis](2026-11-01-restore-preview-owner.md): State leitet Policy/Referenz/Digest aus erfolgreichem Pointjob und privater Zielbindung ab, prüft frische Rechte, liefert bereinigte Vorschau und delegiert Anlage an denselben atomaren Owner. Native Serverrestoreprobe mit diesem Auswahlpfad unter Race bestanden. Öffentliche HTTP-/Browseranbindung und Dateibaumvorschau weiter offen, keine v1-Freigabe.

## 1. November: tatsächlicher mTLS-Restoreauftrag

[API, Rechte-/Parsergrenzen und nativer Nachweis](2026-11-01-restore-http-owner.md): Vorschau und idempotente Restoreanlage am ausdrücklich provisionierten automatischen Serverprofil. Tatsächlicher HTTPS/mTLS-Auftrag bis selektivem Restore ohne Originalquelle, 257 Einträge unabhängig verglichen, Recoveryneustart und Race bestanden. Browser-/Dateibaumvorschau sowie übrige Releasegates weiter offen. Keine v1-Freigabe.

## 2. November: Browser-Restore und tatsächlicher Formularlauf

[Bedienung, Sicherheitsgrenzen, Screenshots und Nachweise](2026-11-02-browser-restore-flow.md): gemeinsame Auswahl-/Vorschau-/Anlageseiten auf Deutsch/Englisch, Dark/Light, 390px und Unsaved-/CSRF-/Scopeprüfung. Echter nativer API- und Webformular-Restore ohne Originalquelle jeweils 257 Einträge korrekt, ein Versuch, Server-Recoveryneustart; Native-Race 68,392 s bestanden. Nativer Dateibaumbrowser, weitere Point-/RPOinformation und übrige Releasegates weiter offen; keine v1-Abnahme. Vorherige CI-Läufe 41326965921 und 41327541933 jeweils terminal erfolgreich.

## 2. November: Directoryprojektion und native Lockentscheidung

[Dateikatalogteilplan](../architecture/2026-11-02-native-catalog-browser.md), [Komponentenprüfung und offene Integration](2026-11-02-restore-directory-projection.md): native cat-Readlocks gegen fixierte Herstellerquellen geprüft; keine neue unkoordinierte Secret-/Lockpipeline. Reine 25er-Directoryseiten auf vollständigem Katalog, Sanitization/Symlink-/Pfad-/Abbruch-/Race-/Fuzztests implementiert. Noch keine öffentliche/native Dateibaumbrowserfreigabe; gemeinsamer persistenter Metadatenjob und vollständige Recovery/UI erforderlich. Vorherige CI 41365502510 für 00a01ea terminal erfolgreich.


## 2. November: dauerhafte Katalogaufträge, noch kein Dateibaumbrowser

[Schema 13](2026-11-02-catalog-intents.md) ergänzt eigene kataloggebundene Metadatenaufträge im bestehenden Store/Runner: frische RestoreNew-Rechte, unveränderliche Point-/Zielbindung, atomarer Job/Intent/Audit und genaue private Claimfähigkeiten. Gemeinsame Quellen-/Repositorylocks verhindern parallele Backupstarts während eines geclaimten Katalogauftrags. Generische Jobanlage verweigert catalog; vorhandene native Adapter beanspruchen es nicht. Kein Ziel oder nativer Prozess aus der bloßen Absicht.

Explizite Migration aus 1–12 und isolierte Recoveryarchive 4–12 bleiben erforderlich; kein automatisches Open-Upgrade. Der Tabellenumbau hält Fremdschlüssel aktiv und kopiert den begrenzten Graph ausschließlich in Memorytempstore. Populierte Restore-/Ablehnungs-/Admission-/Sperr-/Pooldaten, unabhängige Vorherkopie und echter Prozessverlust vor Commit sind geprüft. Native Restores nach tatsächlicher Migration aus 9 und 12 auf Rocky10 bestanden; keine Qualifikation der separaten Labor-VM. Native Catalogausführung, dauerhafter Ergebnis-/Recoverybeleg, berechtigtes Seitenlesen und der eigentliche Dateibaumbrowser bleiben Folgearbeit. Keine zusätzliche Paket-/v1-Freigabe.


Fortsetzung: [bereinigtes privates Katalog-Anzeigeformat](2026-11-02-restore-directory-projection.md#fortsetzung-privates-bereinigtes-anzeigeformat) mit kanonischer begrenzter Kodierung/Dekodierung und derselben Seitenausgabe wie native Projektionen. Manipulations-/Parent-/Symlink-/Quota-/Roundtrip-/Parallelitätsfälle, Go/Vet/Race/Cross-Builds und beide Katalog-Fuzztargets bestanden. Noch keine Ergebnisdateien, native Catalogausführung oder öffentliche Seiten. Schema-13-Block 840e162 ist mit allen acht CI-Jobs erfolgreich; dieser Formatbaustein ist getrennte Folgearbeit. Alle übrigen Freigabegates bleiben offen.


## 2. November: tatsächliche native Katalogausführung am gemeinsamen Runner

[Privates CatalogJobs-Profil mit gebundenen Resultaten und Reconciliation](2026-11-02-native-catalog-execution.md) implementiert. Aktueller Claim/Vault, tatsächliche native Point-/Katalogprüfung ohne Original am ursprünglichen Pfad, vollständiges Runtime-/Intentbinding, nur bereinigtes Payload, gemeinsamer Store.Resolve und bidirektionale Recovery. Internes CatalogDirectory prüft frische Rechte, endgültige State-/Ergebnis-/Point-/Zielbindung und Lesegültigkeit; kein neuer öffentlicher Endpunkt oder Dateibaumbrowser.

Alle 264 Einträge einer unabhängigen Quellmetadatenmanifestprobe stimmen vor/nach Adapterneustart überein. Native Teilpublikation, Controllerverlust mit gehaltenen Sperren, fehlende/manipulierte Belege, selbstkonsistente Fälschungen ohne bestätigte State-Referenz und tatsächlicher Claimverlust am gestoppten eigenen nativen Leser geprüft. Finale Native-Race-Matrix 134,055 s bestanden; Go/Vet/Paket-Race/Cross-Builds/Fuzz und unveränderter tatsächlicher API-/Webformular-Restore 60,249 s bestanden. Bestehende Runtimes werden nicht still hochgestuft.

Physische Retention bleibt nötig: 32 Payloads/256 MiB insgesamt, 64 MiB je Payload, abgelaufene private Dateien zählen weiter; kein automatisches GC bis zur qualifizierten Tombstone-/Teildelete-/Wiederanlaufbehandlung. Öffentliche Server-/UIintegration, weitere Plattform-/Scale-/Metadaten-/Betriebs-/Labor-VM-Gates bleiben offen. Kein weiteres Arbeitspaket geschlossen und keine v1-Freigabe. Vorheriger Formatblock 995e8d1 ist mit [CI 41370792501](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41370792501) terminal erfolgreich, alle acht Jobs.


## 2. November: physische Katalogretention und Ablaufbelege

[Privater Katalogretentionsowner](2026-11-02-catalog-retention.md) ergänzt: endgültige bestätigte Erfolge/protokollierte Abwesenheiten, feste 24-h-Grenze, dauerhafter State-/Request-/Result-/Payloadbezug, Staging → synchronisierte Ablaufentscheidung → exakte Dateientfernung. Abschlussbelege bleiben bestehen; kein Backup oder Restoreziel wird gelöscht. Leser, Inspektion und Wartung verwenden denselben Mutex. Aktive/queued/reconciling/unbekannte Vorgänge bleiben ausgeschlossen.

Tatsächlicher privater nativer Ablauf mit vier parallelen Lesern, unverändertem Point/Request/Result, physischer Cachefreigabe, Zeitrücksprung, drei Teildelete-Neustartzuständen und frischem Reload qualifiziert. Drei tatsächlich unterbrochene native Reads werden erst nach endgültigem failed mitsamt protokollierter Abwesenheit bereinigt; nichtendgültige Versuche bleiben erhalten. Prozessverlust nach sechs Dateisystemgrenzen separat geprüft. Komplette Native-Race-Matrix 193,668 s bestanden, Paket-Race 17,489 s, Go/Vet/Fuzz/Cross-Buildprüfungen bestanden. Zeitvorschub erfolgt nur im internen Test-Clockparameter; kein Hostzeit-/Powerwechsel oder behaupteter realer 24-h-/Hardwaretest.

Windows-Fixturekorrektur ac1849d ist mit [CI 41426563884](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41426563884) vollständig grün. Vorheriger 0a24744-Run war wegen fehlendem Supported-Guard der neuen FS-Fixtures nicht insgesamt erfolgreich. Produktplattformgrenzen wurden nicht gelockert. Öffentlicher Server-/UIanschluss und alle weiteren Scale-/Plattform-/Betriebs-/Labor-VM-Gates bleiben erforderlich; kein Arbeitspaket-/v1-Abschluss.


## 2. November: öffentlicher mTLS-Kataloganschluss

[Server-/Transportowner für CatalogJobs](2026-11-02-catalog-http-owner.md) implementiert: ausdrückliches privates catalogs-Profil, gleiche Registry-/Manifest-/SourceProcessgrenzen, gemeinsame atomare Anlage sowie frisches Ergebnis-/Scope-/Point-/Zielchecking. POST-Status und begrenzte POST-Verzeichnisse tragen keine privaten Roots/Digests/Snapshots und keine Dateinamen in URLs. Statusmodell umfasst wartend/laufend/reconciling/fehlgeschlagen/verfügbar/abgelaufen/nicht verfügbar; es ist keine zweite Berechtigungslogik.

Tatsächlicher mTLS-/Runner-/Vault-/Engineablauf ohne Original, vollständiger unabhängiger 264-Einträge-Metadatenvergleich, stabile Retry-ID/ein Versuch, Auditor-/Scope-/Widerrufgrenzen, tatsächliche Retention und expired ohne Daten nach Serverneustart geprüft. Kombinierte Native-Race-Matrix einschließlich bisheriger Katalog-/Retention-/Manipulationsfälle und bestehender API-/Webformular-Restores 277,064 s bestanden; Go/Vet/Paket-Race/Cross-Builds grün. Die echte DE-/EN-Dateibaumoberfläche sowie weitere Produkt-/Plattform-/Betriebs-/Labor-VM-Gates bleiben erforderlich. Vorheriger Retentionsblock 34f785a mit [CI 41429477645](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41429477645) terminal erfolgreich, alle acht Jobs. Kein neuer Arbeitspaket-/v1-Abschluss.


## 2. November: Dateibaumauswahl im gemeinsamen Browser

[Bedienung, Sicherheitsvertrag, echte Screenshots und Nachweise](2026-11-02-browser-catalog-flow.md): DE/EN-Dateikatalog über denselben Session-/CSRF-/Formowner und ausdrücklich gepinntes privates Profil. Stabile eigene Metadatenjobkennung, 25er-Verzeichnis-/Parent-/Seitennavigation, kanonisches Hinzufügen/Entfernen und Übernehmen in die bisherige Vorbereitung/Vorschau/Anlage. Empty/queued/expired/failed sichtbar, kein stiller Retry und keine Pfade in URLs/Storage. Drei echte Chromium-Zustandsmatrizen in DE/EN/Dark/Light/System, 390px, Tastatur, 28 axe-Ansichten ohne gefundene Verstöße; bestehende 39 Browserprüfgruppen und Restoreprobe weiterhin bestanden.

Zusätzlicher tatsächlicher nativer browser-catalog-Raceablauf ohne Originalquelle bis unabhängig geprüftem 257-Einträge-Restore bestanden; abschließende API-/Webformular-/Katalog-Racematrix 106,443 s bestanden; getrennt von synthetischen UIprojektionen. Vollständige Go-/Vet-/Server-Race-/Crossbuildprüfungen bestanden. Backendanschluss f8a31e55 hat [CI 41433342662](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41433342662) terminal erfolgreich, alle acht Jobs. Weitere Informations-/Plattform-/Hardware-/Betriebs-/Sicherheits-/Labor-VM-Gates bleiben offen, keine Paket-/v1-Abnahme.


Dateibaum-UIstand 07ffea8a: [CI 41436402532](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41436402532) terminal erfolgreich, alle acht Jobs einschließlich neuer Linux-Katalogbrowsermatrix und Linux-/macOS-Race. Gezielte Root-Symlink-/unsupported-Buttonassertions danach zusätzlich im TLS-/Chromiumtest bestanden; reine Nachweisverstärkung. Nächster tatsächlicher AP08-/REQ-OPS-003-Restpunkt: vollständige gemessene Restorelaufzeit und sichtbarer geprüfter Quellzeitpunkt; vorhandene VerificationMillis sind ausschließlich Inhaltsprüfdauer und dürfen nicht als volle Restorezeit ausgegeben werden. AP08/AP09/v1 bleiben offen.


## 2. November: native Restorelaufzeit und historischer Quittungsleser

[Messdefinition, Format-1-Kompatibilität, Format-2-Belege und tatsächliche Tests](2026-11-02-restore-timing-receipt.md): monotone native Ausführung bis unabhängig geprüftem Abschlusskandidaten, Inhaltsprüfdauer getrennt; keine erfundene Zeit bei fehlendem Livezeitgeber. Unveränderliche eigene Messung, bestehender State-Commit-/Unlockowner und frischer scoped historischer Leser ohne Engine-/Secretpipeline. Neue native Race-Matrix mit sechs Abschluss-/Recovery-/Manipulationsfällen **218,571 s** bestanden; strukturierter Fuzzer 73.880 Ausführungen bestanden. Noch kein öffentlicher API-/UIanschluss dieser Quittung. Alte Controller verweigern neue Completionformate geschlossen; Updaterrollback ist vor Produktfreigabe gesondert zu qualifizieren. Weitere v1-Gates unverändert offen.

Nachtrag zum bisherigen UIstand: Testnachtrag db8adc30 / [CI 41437505098](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41437505098) ebenfalls terminal erfolgreich, alle acht Jobs. Keine CI-Abrechnungssperre aktuell aus diesen Läufen belegt.
