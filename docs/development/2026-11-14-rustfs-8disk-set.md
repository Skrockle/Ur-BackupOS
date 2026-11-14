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