# AP14: Gebundenen RustFS-Slotplan mit Linux-Inventar vergleichen

24. November 2026, Gitea #17. REQ-STOR-001/002, SEC-006/009/021. Nur lesender Entwicklungsnachweis, siehe [Entscheidung](../architecture/2026-11-24-rustfs-inventory-preview.md). `storage-plan` bleibt der historische RAID6-Modellchecker; dieser Befehl prüft stattdessen das private Acht-Slot-LUKS2/XFS-Profil.

`expected-slots.json` ist eine **separat** aus den erwarteten Medienidentitäten erstellte Liste von exakt acht Objekten mit `id`, `mount`, `luks_uuid` und `xfs_uuid`. Die UUIDs nicht nachträglich aus der zu prüfenden Aufnahme kopieren. Keine UUID oder Mountinformationen in gemeinsame Logs legen. Aufnahme und Ergebnis nur in einem eigenen privaten Arbeitsverzeichnis ablegen; diese Befehle lesen Geräteinformationen, öffnen keine LUKS-Container und ändern keine Mounts:

```bash
set -euo pipefail
umask 077
LC_ALL=C lsblk --json --tree --bytes \
  --output TYPE,MAJ:MIN,SIZE,FSTYPE,FSVER,UUID,MOUNTPOINTS,WWN > lsblk.json
jq -n --slurpfile slots expected-slots.json --slurpfile captured lsblk.json '
  {format:1, slots:$slots[0], lsblk:($captured[0] | walk(
    if type == "object" and has("maj:min")
    then .device_number = .["maj:min"] | del(.["maj:min"])
    else . end))}' > inventory.json
urbackupos-check rustfs-inventory inventory.json
```

Der Vergleich verlangt zwei zusammengehörige UUIDs pro Slot, acht unterschiedliche beobachtete Kernelplatten und Mapper sowie je einen exakten Mountpfad. Mehrfach sichtbare Bindungen, Aliase, beobachtet gleiche WWNs, fremde Mapper-/Dateisystemtypen und fehlende Mounts liefern Exit 1 ohne Plan. Kennungen werden nur als Slot und Momentaufnahme der Gerätenummer ausgegeben, keine Mountpfade oder UUIDs. Die Vorschau der oberen Kapazitätsgrenze verwendet ausschließlich sechs mal die kleinste gemessene Mappergröße; XFS-Metadaten, RustFS-Overhead und freie Kapazität sind nicht darin enthalten.

Auf `ur-backupos-dev` wurden die erwarteten Identitäten der acht bekannten virtuellen Labormedien unabhängig über `cryptsetup luksUUID`, `findmnt` und `blkid -p` gelesen und gegen eine getrennte `lsblk`-Aufnahme (util-linux 2.40.2) verglichen. Das native CLI lief unter UID 1000 zweimal mit bytegleicher Ausgabe. Acht verschiedene Gastplatten zu je 21.474.836.480 Byte und acht Mapper zu je 21.458.059.264 Byte ergaben 128.748.355.584 Byte als EC:2-Obergrenze auf Mappingebene. Dieselbe native CLI hat eine falsche XFS-UUID und eine duplizierte Gerätenummer in synthetischen Kopien der Aufnahme jeweils ohne Ausgabe verweigert. Es wurden keine Geräte, Mounts, Buckets oder Daten geändert. Die Aufnahme bestätigt weder zwei unabhängige physische Medien noch den aktuellen RustFS-Schutzgrad, Reparatur oder Restaurierbarkeit.
