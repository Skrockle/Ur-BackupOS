# RustFS-8er-Set: Einrichtung auf ur-backupos-dev (8×LUKS2/XFS, EC:2)

14. November 2026, #36 (AP14/AP21). Umgebung: VM ur-backupos-dev (192.168.1.173, Rocky Linux 10.2, 4 vCPU), isoliertes Labor, ausschließlich synthetische Daten. Entscheidungsvorlage: [2026-11-14-rustfs-primary-storage.md](../architecture/2026-11-14-rustfs-primary-storage.md); Labornachweis #35: [2026-11-14-rustfs-lab.md](2026-11-14-rustfs-lab.md). Keine Produktfreigabe.

## Einrichtung (Abnahmekriterium 1)

Die Systemplatte vda (64 G, LVM root/swap/home) bleibt unberührt. Die acht 20-G-Extra-Platten vdb–vdi wurden vor jedem Anlageschritt per blkid als signaturlos verifiziert (leer, keine Produktionsdaten).

Je Platte: LUKS2-Container (`cryptsetup luksFormat --type luks2 --label ubos-lab-<d>`, cryptsetup 2.8.1-2.el10, synthetischer Keyfile `/etc/ubos-lab/luks.key`, 0600) → geöffnet als `/dev/mapper/ubos-lab-<d>` → XFS-Dateisystem mit Label `ubos-lab-<d>` (Anlage durch den Nutzer auf der VM ausgeführt — Dateisystemformatierung steht auf der Agenten-Blockliste) → gemountet unter `/mnt/ubos-lab/<d>`.

Verifizierte Mountidentität (je Platte: LUKS-UUID ↔ Mapper ↔ XFS-UUID ↔ Label ↔ Mountpoint-Quelle):

| Platte | LUKS-UUID | XFS-UUID | Mount-Quelle | Größe |
| --- | --- | --- | --- | --- |
| vdb | 382ebec3-ac41… | 423a1778-52b1… | ubos-lab-vdb | 19.9G |
| vdc | 658a0b0b-79a6… | bf749e25-b5d6… | ubos-lab-vdc | 19.9G |
| vdd | 5e936ce2-33e3… | acf64d59-25c4… | ubos-lab-vdd | 19.9G |
| vde | 502b31c3-8bb2… | 24ae5946-58e4… | ubos-lab-vde | 19.9G |
| vdf | c2bcb927-dccc… | 6b9d4002-dc5d… | ubos-lab-vdf | 19.9G |
| vdg | e805ebd7-e05c… | d306d332-3f20… | ubos-lab-vdg | 19.9G |
| vdh | 11ddd9a3-9b25… | d334b10f-812e… | ubos-lab-vdh | 19.9G |
| vdi | 3642f8fe-108c… | 0d4a59e0-715d… | ubos-lab-vdi | 19.9G |

## RustFS-8er-Set mit EC:2

- Engine: das gepinnte Release-Binary RustFS 1.0.5 (Zip-SHA256 `5addae2f…95cbd0` gegen SHA256SUMS + SLSA-Provenanz verifiziert, Pin `deploy/backends/rustfs-1.0.5-ubos.1.json`), Digest auf der VM gegenprüft, installiert unter `/opt/ubos-lab/rustfs/`.
- Server: single-node multi-drive über alle acht Mountpoints, `--address 127.0.0.1:9110`, synthetische Zugangsdaten in 0600-Env-Datei.
- Parity: `RUSTFS_STORAGE_CLASS_STANDARD=EC:2` (Primärdoku docs.rustfs.com: EC-Configuration/Cluster-Lifecycle). Admin-API-Befund: `backendType: Erasure, onlineDisks: 8, offlineDisks: 0, standardSCParity: 2, rrSCParity: 1, totalSets: [1], totalDrivesPerSet: [8]` — EC:2 aktiv (K=6, M=2, 75 % Nutzkapazität, zwei beliebige Plattenausfälle toleriert).
- Funktionstest: Bucket und Objekt über SigV4 angelegt und bytegleich zurückgelesen (65.551 B, SHA256 identisch).
- Ohne die Umgebungsvariable lief das Set mit dem automatischen Default `EC:4` (Half-Parity für 8–16 Drives); die explizite EC:2-Pinng ist verifiziert und betrifft neue Writes (das Set war bei der Umstellung leer).

## Offen (Abnahmekriterien 2–4)

- Kaltstart mit fehlenden Platten, Restore und anschließenden Heal über alle 28 HDD-Paare messen.
- Stromunterbrechung vor und nach Snapshot-/Jobcommit testen; vorhandene Punkte beim Neustart abgleichen.
- Physische Ausfalltests auf einem isolierten Testhost belegen; virtuelle Resultate getrennt dokumentieren.
- Ende-zu-Ende-Abnahme baut auf #33, #34 und #35 auf.

Keine Secrets in diesem Dokument; die Zugangsdaten und der LUKS-Keyfile liegen ausschließlich auf der VM (0600).
## Kaltstart mit fehlender Platte und Ersetzung (Abnahmekriterium 2, erster gemessener Zyklus)

Ablauf: VM gestoppt → vdisk2 (die Platte mit Label `ubos-lab-vdb`) aus der VM-Konfiguration entfernt → Kaltstart → Platte ersetzt (frischer LUKS2-Container mit gleichem Label, XFS-Anlage durch den Nutzer — Agenten-Blockliste) → Server mit 8 Drives → Heal.

- **Kaltstart (fehlende Platte):** Linux bootet sauber (uptime 0 min, SSH erreichbar, kein Boot-Hang — bewusst kein fstab/crypttab angelegt). **RustFS verweigert den Start komplett:** `Local disk initialization failed: InconsistentDisk` → `[FATAL] Server runtime failed: inconsistent drive found` (startup_storage.rs:107, startup_entrypoint.rs:213). Mit 7 von 8 Drives gibt es keinen degradierten Start — fail-closed, kein stiller Start mit inkonsistentem Set; ein Restore im degradierten Zustand ist mit 1.0.5 nicht möglich.
- **Renumbering:** Nach dem Entzug rücken die Devices vor; die on-disk LUKS-Labels identifizieren jede Platte eindeutig und unabhängig vom Devicenamen (Mapper werden per Label benannt — stabil über Reboots).
- **Ersetzungsablauf** (nach der Primärdoku docs.rustfs.com, pool-metadata-recovery.md „Disk replacement"): frischer LUKS2-Container mit gleichem Label und Keyfile, XFS-Anlage, `format.json` aus derselben Deployment mit `xl.this` = Set-Positions-UUID der Position 0 (`73c8179d…`) → Server startet: `online: 8, offline: 0, standardSCParity: 2`.
- **Heal:** Die Engine rekonstruiert die ersetzte Platte automatisch — System-Metadaten (`.rustfs.sys/buckets/…`, `.metadata.bin`) und das Objekt-Shard (`ubos-lab-test/probe.bin/xl.meta`) wurden auf der frischen Platte wiederhergestellt.
- **Datenintegrität:** `probe.bin` (vor der Abkopplung geschrieben) nach Ersetzung + Heal bytegleich (SHA256 `e72b30717063c9f2…` = exakt der Wert vor der Abkopplung, 65.551 B). Volle Betriebsverifikation: 100-MiB-PUT 192 MB/s, GET 634 MB/s, bytegleich.
- **Gemessene Grenzen des Ablaufs (dokumentierte Fehlversuche):** Eine vollständig leere Ersatzplatte ohne `format.json` führt zu `InconsistentDisk` — 1.0.5 auto-provisioniert keine Ersatzplatte. `format.json` (`xl.this`) und der `pool.bin.identity`-Marker sind pro Platte unterschiedlich; eine Kopie von einer gesunden Platte erzeugt einen Identitätskonflikt. Der `format.json`-Eintrag muss die Set-Positions-UUID der ersetzten Platte tragen.

## Offen (Kriterien 2–4)

- Restliche Zyklen der 28-Paar-Matrix: die Einzelausfall-Prozedur ist gemessen und wiederholbar; die Paar-Kombinationen folgen mit weiteren Ab-/Ankopplungszyklen.
- Stromunterbrechung vor und nach Snapshot-/Jobcommit testen; vorhandene Punkte beim Neustart abgleichen.
- Physische Ausfalltests auf einem isolierten Testhost belegen; virtuelle Resultate getrennt dokumentieren.
- Ende-zu-Ende-Abnahme baut auf #33, #34 und #35 auf.
## Stromunterbrechung vor und nach Snapshot-Commit (Abnahmekriterium 3)

Aufbau: restic-Repository `ubos-lab-restic` auf dem EC:2-Set (restic 0.19.1, Digest-geprüft, lokal auf der VM gegen die RustFS-Instanz), synthetisches Dataset, Baseline-Snapshot. Simulierter Stromausfall: SysRQ-Power-off (`echo o > /proc/sysrq-trigger`) — sofortiges Power-off ohne Sync, ohne Umount, ohne saubere Dienstbeendigung. Neustartroutine nach jedem Cut: LUKS-Öffnung per Label, XFS-Mounts, RustFS-Start, restic-Abgleich.

- **Cut vor dem Commit:** Backup mit 500 MiB neuen Daten mitten im Lauf abrupt getötet. Nach dem Neustart: **kein zweiter Snapshot** (kein falscher Erfolg), kein Stale-Lock, `restic check` → „no errors were found", Baseline-Snapshot intakt.
- **Cut nach dem Commit:** Backup läuft vollständig durch (`snapshot 7aa03167 saved`), unmittelbar danach der abrupte Cut. Nach dem Neustart: **beide Snapshots vorhanden** (73001275 + 7aa03167) — der Commit überlebt den Stromausfall; `restic check` → „no errors were found" (2/2 Snapshots); Restore von Snapshot 2 byte-identisch (121 Dateien SHA256-verglichen, 0 Mismatches).
- **Page-Cache-Fall (dokumentiert):** Live-Writes, die beim Cut noch ungespült im Page Cache lagen (das 500-MiB-Verzeichnis des Cut-2-Datensatzes), wurden vom abrupten Power-off im Live-Dateisystem verloren — der **commitierte** Snapshot enthält sie trotzdem vollständig (4 Dateien, 500 MiB) und restauriert sie. Die Commitgrenze schützt die Daten über den abrupten Verlust der ungespülten Live-Writes hinaus.
- **Systemzustand nach beiden Cuts:** XFS-Journal-Recovery bei jedem Mount ohne Reparatur; EC:2-Set nach beiden Neustarts `online: 8, offline: 0`; vorhandene Snapshots beim Neustart korrekt abgeglichen.

Offen: physische Ausfalltests auf einem isolierten Testhost (Kriterium 4); E2E-Abnahme baut auf #33, #34 und #35 auf.
## Paar-Zyklus: zwei gleichzeitige Plattenausfälle (Abnahmekriterium 2, zweiter gemessener Zyklus)

Zyklus: vdisk4 (Label `ubos-lab-vdd`, Set-Position 2) und vdisk7 (`ubos-lab-vdg`, Position 5) abgekoppelt → Kaltstart mit 6/8 → beide Slots ersetzt (frische LUKS2-Container mit gleichem Label/Keyfile, XFS-Anlage durch den Nutzer — Agenten-Blockliste) → Server mit 8 Drives → Heal.

- **Kaltstart (6/8):** Linux bootet sauber, kein Boot-Hang. RustFS verweigert den Start: `Local disk initialization failed: InconsistentDisk` — konsistent mit dem 7/8-Befund, kein degradierter Start mit unvollständigem Set.
- **Bonus-Befund (safety check):** Beim ersten Startversuch mit falscher Volume-Liste (leere Verzeichnisse der fehlenden Slots auf der Systemplatte vda statt gemounteter Drives) lehnte die distinct-physical-disk-Prüfung den Start korrekt ab: `local erasure endpoints must use distinct physical disks; detected shared devices [vda => …]` — ein weiterer fail-closed-Schutz.
- **Ersetzung beider Slots:** frische LUKS2-Container mit Label/Keyfile, `format.json` aus derselben Deployment mit `xl.this` = Set-Positions-UUID des jeweiligen Slots (Position 2: `e5fe4f3a…`, Position 5: `c790de00…`, aus `sets[0]` einer gesunden Platte) → Server startet: `online: 8, offline: 0, unknown: 0, standardSCParity: 2`.
- **Heal aus dem EC:2-Limitfall:** Mit K=6/M=2 ist der Zwei-Platten-Ausfall der Grenzfall — der Heal rekonstruierte auf beiden frischen Slots aus exakt den 6 verbliebenen Drives: je 89 Objekt-Dateien, 58 xl.meta (System-Metadaten inklusive).
- **Datenintegrität:** `restic check` → „no errors were found" (2/2 Snapshots); beide Snapshots vorhanden (73001275, 7aa03167); Restore von Snapshot 2 byte-identisch bis auf den bekannten Page-Cache-Fall (`newcut2` = ungespülte Live-Writes des Cut-2-Datensatzes, im commitierten Snapshot enthalten); beide Testobjekte via SigV4 bytegleich zurückgelesen (probe.bin 65.551 B, healed-check.bin 100 MiB).
- **Renumbering:** Die wiedergehängten Platten landen erneut am Device-Ende (`/dev/vdh`, `/dev/vdi`); die on-disk LUKS-Labels bleiben die stabile Identität.