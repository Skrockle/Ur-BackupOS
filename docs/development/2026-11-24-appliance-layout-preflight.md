# AP19: Lesende Platzvorschau für das Appliance-Einzelmedium

Gitea #22/#33, Entwicklungsstand vom 24. November 2026. Vertrag und Grenzen: [Entscheidung](../architecture/2026-11-24-appliance-layout-preflight.md).

```json
{"format":1,"profile":"usb","medium_bytes":32000000000,"efi_bytes":536870912,"slot_bytes":6442450944,"slot_payload_bytes":5000000000,"service_bytes":8589934592}
```

```bash
go run ./cmd/urbackupos-check appliance-plan input.json
```

Das Modell benötigt 22.013.804.544 Byte auf dem angegebenen Einzelmedium, einschließlich jeweils 1 MiB vor und nach den vier Partitionen. Auf einem synthetischen Medium mit 32.000.000.000 Byte bleiben 9.986.195.456 Byte unpartitioniert. `profile: "ssd"` berechnet die gleiche Lage ohne zweites Medium. Es gibt keinen standardmäßigen Gerätepfad, keine Schreiboption und keine Installationsfreigabe. Die Dienstegröße benennt die reservierte Partition, nicht den nach LUKS2/XFS frei verfügbaren Platz; die Slot-Nutzlast ist eine angegebene entpackte Größe, kein verifiziertes Image.

RED: Vor der Änderung ist `appliance-plan` unbekannt (Exit 2). GREEN: USB/SSD und exakte Kapazität sind gültig; ein Byte unter dem Limit, überschrittene Slotgröße, angeglichene Doppelfelder, nicht ausgerichtete/überlaufende Größen und Geräteoptionen werden ohne Plan abgewiesen. Ein natives CLI-Binary wurde mit beiden Profilen und dem Ein-Byte-Negativfall ausgeführt. Weder eine Partitionstabelle geschrieben noch gebootet. Reproduzierbare Paketbündelung, signierte Image-Zulassung und Boot-/Persistenztests bleiben offen.
