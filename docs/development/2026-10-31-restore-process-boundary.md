# Geprüfter Linux-Baustein für isolierte Restores

31. Oktober 2026, AP08 #17 / AP04 #14, Folgepunkt für AP05 #15. [Entscheidung und Sicherheitsprüfung](../architecture/2026-10-31-restore-process-boundary.md). REQ-ARCH-002/003, REQ-RESTORE-001/002; SEC-003/006/008/011/012/016/020/021. Dies ist eine integrierte native Prozessgrenzprobe, kein fertiger öffentlicher Restoreablauf und keine v1-Freigabe.

## Gemeinsamer Baustein und Anschluss

`internal/restoreview` liefert ein festes Go-Startprofil und den Aufbau einer privaten User-/Mount-/Netzwerkansicht ausschließlich in einem eigenen unprivilegierten Kindprozess. Die vorhandenen Pakete `nativeexec`, `privatefs` und `sourceguard` bleiben die gemeinsamen Pin-/Datei-/Kernelowner. Keine neue Backupengine, Fremdsprache, Shellintegration oder Fremdabhängigkeit. Das reale native Probeprogramm ist das kompilierte Go-Testkind; ein gepinnter produktiver Restore-Launcher mit eigenem Watchdog/Protokoll steht noch aus.

Die Ansicht enthält eine read-only Engine, read-only Repositorydaten, das exakt zugehörige beschreibbare Locks-Kind, eine neue private Zielbox und Scratch. Ziel/Scratch/Locks sind noexec/nosuid/nodev. Die begrenzte neue tmpfs-Wurzel selbst ist read-only. Nur die eigene FDdirectory wird unter `/proc/self/fd` eingeblendet; Hostroot, fremde Prozesse, `/proc/self/root` und `/proc/sys` fehlen. Echte PIDs bleiben für native Sperren erhalten. Die neue Netzwerknamespace erhält keine Konfiguration; allgemeines UDP wird ebenso wie TCP vom Hostnetz getrennt.

Beim Aufbau sind nur SYS_ADMIN/SYS_CHROOT in der neu angelegten eigenen Usernamespace temporär vorhanden. Die reale nicht privilegierte UID/GID wird identisch abgebildet. Mount-/Netzwerknamespace müssen genau dieser neuen Usernamespace gehören, bevor eine Mountaktion erfolgt. Rootpropagation wird davor rekursiv private. Gehaltene Fähigkeiten werden im geklonten Mountkontext erneut geöffnet und gegen dieselbe Inodeidentität geprüft; nach chroot bleiben ausschließlich neue Mountview-FDs. Ursprüngliche Hostmount-FDs, Ambient-/Permitted-/Effective-/Inheritablecapabilities werden vollständig entfernt, no-new-privileges gesetzt. Danach zusätzliche Landlockgrenze, Descriptorwhitelist und direktes exec auf dem gehaltenen OS-Thread. Fehler verlangt Prozessende; kein Fallback, erneuter Versuch oder Weiterlaufen des Controllers in dieser Ansicht.

Der öffentliche `sourceguard.SealRestoreForExec`-Baustein verweigert gewöhnliche beschreibbare Hostmounts und verlangt die vorbereiteten read-only/noexec-Rollen. Seine untere Landlockpolicy wird getrennt getestet: Sie allein stellt keine Metadatenisolation her. Nichtleeres Ziel und falsches Locks-Kind werden bereits vor Runtimeanlage/Mounts verworfen. Eine leere Directory ist allein noch kein Beweis neuer autorisierter Zielanlage: Der künftige gemeinsame Zielowner muss diese Autorität separat liefern.

## Tatsächlich ausgeführte Nachweise

Rocky10 **192.168.1.119**, Linux/amd64, Kernel 6.12 / Landlock ABI 6, Go 1.27.3; ausschließlich neu erzeugte synthetische Daten in privaten Laborverzeichnissen. Separate VM **192.168.1.173** unverändert ohne Zugang/Ausführungsnachweis.

- Tatsächliches gepinntes restic restauriert bei nicht verfügbarer Originalquelle alle **264 Manifesteinträge** durch die neue private Ansicht. SHA256/Größe/Typ/Modus/mtime/user-xattr/Symlinkvergleich sowie echte Hardlinkidentität stimmen überein. Normale native Repositorysperren bleiben aktiv; kein `--no-lock`.
- Der wirkliche Engineprozess wird über pidfd angehalten; State T und der tatsächliche Engineinode werden vor Prüfung bestätigt. Nachgewiesen: null Permitted-/Effective-/Inheritable-/Ambientcapabilities, no-new-privileges, andere User-/Mount-/Netzwerknamespace, unveränderte PIDnamespace und read-only private Wurzel. Danach Fortsetzung und vollständiger Restore.
- Direkte chmod/fchmod/chown/xattr/utime-Versuche gegen Repository/Engine werden **vor Landlock** durch read-only Mounts verweigert. Ursprüngliche Rollen-FDs sind geschlossen; Host-/Prozessrootpfade fehlen. Target/Scratch und ausschließlich die native Locks-Directory bleiben beschreibbar. UDP zum Hostloopback und Ausführung einer ins Ziel kopierten Engine werden ebenfalls vor Landlock verweigert.
- Absichtlich falsche native Zielargumente dürfen weder ins Repository noch in die Originalquelle schreiben. Ein nativer Snapshotlöschversuch erreicht die read-only Ablehnung; weil restic EROFS wiederholt, beendet der Test ausschließlich seine eigene Prozessgruppe begrenzt. Erst nach Wait und bestätigter Gruppenquieszenz erfolgt normales stale-only unlock. Repositorymanifest einschließlich gesunder Snapshotdatei ist unverändert, vollständiger `check --read-data` besteht.
- Marker und Rootmetadaten der gleichnamigen lebenden Originalersatzdirectory sowie die gesamte Mountansicht des Elternprozesses bleiben unverändert. Kein Hostmount, Gerät, Produktionsdatum, externer Dienst, Sysctl, Strom-/Cloud-/Kostenwert verändert.
- Falsche Lockbindung und bereits belegtes Ziel starten keine Engine, erzeugen keine Runtimewurzel und erhalten bestehende Daten. Reiner Modellprozess ohne Namespace, falsche UIDabbildung, fehlende Mount-/Netzwerknamespace oder fehlende temporäre Capabilities werden vor Setup verworfen. Keine Weiterführung ohne Schutzgrenze.

Gezielter abschließender nativer Lauf bestanden: **10,681 Sekunden**. Go-Gesamttests, Vet, Race der betroffenen Kernel-/Namespacepakete und Crossbuilds Windows/amd64 sowie macOS/arm64 bestanden. Die vollständige native Racematrix mit neu aus aktuellem Stand gebautem Source-Launcher bestand in **338,719 Sekunden**. Darin bestand die neue Restore-/Metadaten-/Namespace-/Negativprobe unter Race in **11,57 Sekunden**; bestehende native Store-/Vault-/Gateway-/Server-/Source-/Abbruch-/Teilfehler-/Migrations-/Restorematrix ebenfalls bestanden. Unsupported Windows-/macOS-Codepfade verweigern die Funktion. Ein dortiger Build ist kein Laufzeit-/Restorebeleg.

## Beobachtungen, Korrekturen und Grenzen

Der erste Versuch `--target /proc/self/fd/N` scheiterte: natives restic behandelt den abschließenden Procfs-Link nicht als Restoreverzeichnis. Das Ziel ist deshalb ein neuer echter Kindpfad unter der privaten Zielbox. Im privaten Namespace lautet er fest `/target/content`.

Die stärkere Ansicht ist nötig, weil Landlock ABI 6 weder alle Dateimetadaten noch allgemeines UDP schützt. Das ist anhand der Kernelreferenz und separater nativer Prüfungen ausdrücklich berücksichtigt. Die bisherigen Source-Backupprofile müssen diese Lücke vor allgemeiner Plattform-/Betriebsfreigabe ebenfalls schließen; ihre bestandenen lokalen Tests bleiben eng begrenzte Nachweise.

Ein eigener PIDnamespace wurde verworfen, damit native Lock-PIDs dieselben Prozesse bezeichnen wie beim Hostabgleich. Ebenso wurde kein vollständiges procfs eingeblendet. Bindquellen aus übernommenen Parent-FDs erfordern Wiederöffnung im neuen Mountkontext mit Identitätsvergleich; direkte Bindversuche auf die alten Mountobjekte wurden vom Kernel abgewiesen. Bindremounts erhalten die vorhandenen Atimeflags. Keine dieser Fehlerbeobachtungen berechtigte zu einem ungeschützten Fallback.

Der aktuelle Namespacevertrag mappt ausschließlich die tatsächlich eigene UID/GID. Er qualifiziert **keinen** privilegierten Eigentümerrestore, fremde numerische ACLidentitäten, vollständige POSIX-/Windows-/QNAP-ACLs, NAS-/Netzwerkbackends oder Medien-/Ersatzhostprofile. Solche erforderlichen Metadaten dürfen später weder still verworfen noch trotz Fehler als vollständiger Restore gemeldet werden. Vollständige Rechte-/Identitäts-/Mount-/LUKS-/Hardware-/unabhängige Sicherheitsabnahme bleibt offen.

## Noch erforderlicher Produktanschluss

Punktkatalog und unabhängige Commitbelege, rollenbezogene Punkt-/Ziel-/Auswahlvorschau, dauerhaft auditierte Restoreanforderung, atomare gemeinsame Ressourcenadmission, explizite neue Zielanlage, geschützte Launcher-/Profile-/Guardbindung, frische Vaultfreigabe, erneuerbare Claims, unabhängiger Watchdog und gejointes Prozessende müssen an denselben Store/Vault/Runner angeschlossen werden. Erst danach dürfen dauerhafter Ergebnisbeleg und unabhängiger Inhalts-/Metadatenvergleich einen abgeschlossenen Restore bestätigen. Keine zweite Laborsteuerung als Produkt und kein Joberfolg aus diesem Namespacebaustein. AP04/AP05/AP08 und die übrigen v1-Pakete bleiben offen.

Die für die Regression des bestehenden Source-Launchers aus 7f4acf5+dirty gebauten Entwicklungsprogramme sind keine neuen Restoreprogramme oder signierten Releaseartefakte:

| Build | SHA256 |
| --- | --- |
| Source-Launcher, CGO=0 | `f4c60df6d4243a4f08f1e2590bd84ff6d9819971ee1160b8920dd8ee0674a3ba` |
| Source-Launcher, Race | `6db3231ef690b6edbed079830215e57e05c5044901d3006608bd1cb0ee9524d0` |

Externe Engines bleiben gemäß [Buildprofilen](../../deploy/backends/README.md) unverändert gepinnt. Die tatsächliche [Code-CI 41186714908](https://github.com/Skrockle/Ur-BackupOS/actions/runs/41186714908) zu 1faaea5 wurde vor Jobausführung durch Kontozahlungs-/Ausgabenlimit blockiert (Ubuntu-Checkannotation bestätigt). Keine ausgeführten Prüfschritte und kein erfolgreicher CI-Gate; keine Abrechnungsänderung. Der erfolgreiche Lauf 41153461361 war ausschließlich eine Dependabot-Graphaktualisierung, keine Codeabnahme.

## Bereinigte Prüfprotokolle

[Go-Gesamttests](evidence/2026-10-31-restore-view-go.txt), [Race der betroffenen Kernel-/Namespacepakete](evidence/2026-10-31-restore-view-race.txt), [gezielter nativer Lauf](evidence/2026-10-31-restore-view-native.txt) und [vollständige native Racematrix](evidence/2026-10-31-restore-view-full-native-race.txt). Der Abhängigkeitsgraph des Namespacebausteins und Source-Launchers enthält weiterhin keinen State-/Vault-/age-/Ausstellercode. Keine Freigabe aus diesem Teilblock.

Der nach dem Codecommit ausgeführte [govulncheck-Scan](evidence/2026-10-31-restore-view-vuln.txt) meldet 0 erreichbare betroffene Symbole und 0 betroffene importierte Packages. Ein Hinweis betrifft ein erforderliches Modul ohne festgestellte Nutzung der betroffenen Funktionalität. Das ersetzt keinen unabhängigen Review des eigenen Namespace-/Restorecodes und ist keine pauschale Schwachstellenfreiheit.
