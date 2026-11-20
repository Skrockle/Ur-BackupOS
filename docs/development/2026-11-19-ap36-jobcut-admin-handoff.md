# AP36: Wiederanlauf-Gate, Bestandsrestore und Admin-Dienst

19. November 2026 · Gitea #36 · REQ-STOR-001–004, REQ-RESTORE-001/002, REQ-UI-001–003 · SEC-004/005/009/012/020/021.

Ausgangspunkt: `48c1085d84cea745c4af2c876d8f0b91bf05da2a`, Gitea Actions Run 226 erfolgreich. Die 28 Gast-Kaltstarts blieben unangetastet. Weder der temporäre AP36-Pin noch der offizielle Rückfall-Pin wurde geändert.

## Abrupter VM-Cut: nicht ausgelöst

`ur-backupos-dev` ist als persistenter KVM-Gast eindeutig identifiziert, SSH ist aktiv/aktiviert und die Hypervisorinventur meldet `autostart=true`. Das belegt keinen Wiederanlauf eines einzelnen hart ausgeschalteten Gasts, keinen unabhängigen Konsolenzugang und keine SSH-Erreichbarkeit nach dem Cut. Die vorherige Kampagne dokumentiert einen ausgebliebenen SSH-Wiederanlauf. Außerdem öffnen weder das achtteilige AP36-LUKS-Set noch der bestehende AP03-LUKS-State automatisch beim Boot. Damit fehlt der geforderte nachgewiesene unbeaufsichtigte Rückweg; keine Gastabschaltung, kein Prozessabbruch als Ersatz und kein Eingriff in Tower, Coding-VM oder physische Geräte. Kein Jobcommit-Versuch hinterlassen.

**Sicherer Wiedereinstieg:** Erst außerhalb des Gasts den freigegebenen, auf die VM-ID gebundenen Start-/Konsolenweg und die vollständige Wiederanlaufkette nachweisen. Separate synthetische Jobqueue und S3-Repository vorsehen; zwischen nativem Snapshot und dauerhaftem `Store.Resolve` synchron beobachtbare Phasen instrumentieren. Phasenbeleg außerhalb des Gasts: Boot-ID, Testjob, vollständige Snapshot-IDs, nichtterminaler/terminaler Storezustand. Jeweils nur nach bestätigtem externen Marker unterbrechen. Danach vor Wiederholung Inventur: Vor-Commit kein erfundener Erfolg; Nach-Commit dieselbe Punktreferenz und unveränderte Snapshotmenge, keine Neuausführung. Bei einer ungeklärten Phase anhalten. Kein Hardwaretest.

## Getrennter Bestandsrestore: bestanden

Auf der Labor-VM unter dem vorhandenen AP36-Operationslock und einem 220-s-Gesamtbudget. Vorher 8 Mounts, Loopback-Port 9112 sowie Digest des laufenden `rustfs-1.0.5-ubos.2` und des gepinnten restic geprüft. Bestehendes ausschließlich synthetisches `ap36clean-restic`: `check --read-data` erfolgreich; voller Snapshot aus Paar 6/7 separat in neuem 0700-Ziel restauriert. Vier Dateien byteidentisch; Modus, mtime und Symlinkziel stimmen. Dieselben 87 Snapshot-IDs vor und nach dem Restore. Kein neuer Snapshot, keine Bereinigung. Das ist ein Bestandsrestore, kein Nachweis eines Cuts oder Jobcommits und keine Wiederholung der Paarmatrix.

- [Bereinigter Endbeleg](evidence/2026-11-19-ap36-existing-point-restore.json)
- Persistenter VM-Phasenstand: `/opt/ubos-lab/ap36-clean-v1/night-2026-11-19-restore-6-7/phase.json` (`verified`); Ziel nicht erneut verwenden.

## Bestehender Admin-Dienst: State und TLS wieder aktiv

Auf `ur-backupos-dev` fehlte der Mount, die Unit war in einer Neustartschleife. Den vorhandenen AP03-LUKS2-Container und den vorhandenen geschützten Schlüssel per `--test-passphrase` geprüft, den bestehenden Mapper geöffnet und das XFS unter `/srv/ubos-ap03-state` mit `nodev,nosuid,noexec` eingebunden. Keine Initialisierung, Migration oder Schlüsseländerung. In der vorhandenen Serverkonfiguration nur `browser_origin=https://127.0.0.1:9300` ergänzt; die übrigen Werte einschließlich der Clientbindung gegen die Originalbytes geprüft. Die private Rückfallkonfiguration liegt unter `/etc/urbackupos-ap03/server.json.pre-ap36-browser`. Bestehende Unit aktiv; einziger Listener auf Port 9300 ist `127.0.0.1:9300`. Serverzertifikat gegen die konfigurierte Laborkette verifiziert. Negativprobe über echte SSH-Weiterleitung: ohne Clientzertifikat TLS `certificate required`, kein HTTP. Tunnel nach Probe beendet, nichts auf LAN veröffentlicht.

**Positiver Login offen:** Das einzige konfigurierte Administratormaterial endet am 16. November 2026, 21:51:43 UTC. Keine neue Identität, CA oder alternative Authentifizierung eingerichtet. Für positive Prüfung auf diesem Dienst zunächst die vorhandene Administratorbindung über den bestehenden Offline-Aussteller-/Clientpfad kontrolliert erneuern. Bei geplantem Neustart erneut die exakte LUKS-/Mount-Identität und den Loopback-Listener prüfen. Kein automatisches Unlock aktiviert.

## Übergabe nach der Speicheransicht

Die [Speicheransicht und Browserprüfung](2026-11-19-ap36-storage-browser.md) sind auf `main` in `aab0a57e200332e7c77d86a8c11975b8bd6d6c2d`. Der saubere Build wurde auf der Labor-VM nach `/root/ap03-infra/ap36-night-deploy/storage-server` übertragen und dort per SHA-256 `d919d830e665c8f49801d5249cab2856675fa439a29912398030bccae5a6496c` geprüft. Ebenfalls dort: ein vorbereiteter mTLS-Funktionsprüfer `ap03-probe`, der den bereits vorhandenen verschlüsselten Laborschlüssel nur im Speicher öffnet.

Das Freigabegate für die Erneuerung des abgelaufenen synthetischen Administratorzertifikats (bestehender Aussteller und CSR, gleiche Rolle und gleicher privater Schlüssel) samt Binarywechsel lief ohne Zustimmung ab. Der Befehl wurde nicht ausgeführt. Lesend bestätigt: keine neue Zertifikatsausstellung, Dienst `active` auf dem verschlüsselten Mount, nur Loopback, weiterhin das alte Binary `48be33ce30fb4e4805293716c1920b66ef2b43c8`. Kein Deployment und kein positiver VM-Login behauptet. Den Wechsel erst nach expliziter Freigabe wieder vorbereiten; die reale Beobachtungsquelle separat qualifizieren. Keinen Rohwert oder 8/8 als Heal-Nachweis einsetzen.

## Labordeployment am 20. November 2026

Nach Freigabe die vorhandene synthetische Administratorbindung mit demselben CSR, Schlüssel und Offline-Aussteller erneuert; keine zweite Rolle, kein TLS- oder Netzwechsel. Der erste Start von `aab0a57` (Schema 18) verweigerte den vorhandenen State. Binary und Konfiguration wurden zurückgesetzt, der alte Dienst auf Loopback bestätigt, der verschlüsselte State blieb unverändert. Die ältere Schemabezeichnung 14 in der Betriebsdokumentation trifft auf den tatsächlich laufenden State nicht zu: `PRAGMA user_version` (read-only) und das zuvor eingesetzte Binary weisen Schema 17 aus.

Der exakte Speicheransicht-Commit wurde ohne Konflikt auf die vorherige Serverbasis `48be33ce30fb4e4805293716c1920b66ef2b43c8` übertragen. Laborbranch `lab/ap36-storage-schema17`, Build `60a293e1a50762880c358bc7c9c70bf34a4320dd` (`modified=false`, SHA-256 `e229dcad697b7c96ef5219c04069406c7d48eb4418981514afd893ebf9fab4b9`). Server-/State-Tests, Vet, Format und Build bestanden. Schema 17 blieb erhalten; keine Migration. Die vorbestehende Konfiguration und das ursprüngliche Binary liegen privat unter `/root/ap03-infra/ap36-night-deploy/` als Rückfall.

[VM-Nachweis](evidence/2026-11-20-ap36-storage-deployment.json): Der authentifizierte mTLS-Login und `/admin/storage` lieferten die live beobachtete Kapazität und 8/8 Geräte; die Ersatzpositionen 7/8 wurden über alten Task und aktuelle LUKS/XFS-Identitäten gebunden. Nutzbare Kapazität nach Berechnungsbasis des gepinnten Backends (nur dieses eine achtbreite EC:2-Set, sechs Datenpositionen; nur direkte frische Beobachtungen akzeptiert). Heal bleibt ausdrücklich nicht unabhängig geprüft. Ein getrennter Tunnel/CA-negativer Test ohne Clientzertifikat scheiterte an TLS vor HTTP. Kein neuer LAN-Listener; nur `127.0.0.1:9300`. Der echte Chromiumnachweis für Rechte/Fehler ist synthetisch; die VM-Probe war ein authentifizierter HTTP-Test. Die einmalige Beobachtung verfällt nach 15 Minuten; kein privilegierter Timer oder Dauerpublisher wurde eingerichtet. Der abrupte VM-Cut bleibt separat gesperrt, da ein unbeaufsichtigter Wiederanlauf nicht nachgewiesen ist.
