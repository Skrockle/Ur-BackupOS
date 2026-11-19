# AP36: Neuaufbau des virtuellen Testsets

Stand: 19. November 2026 · Gitea #36 · REQ-STOR-001–004, REQ-RESTORE-001/002 · SEC-009/012/020/021.

## Ziel und Schutzgrenze

Auf `ur-backupos-dev` sind ausschließlich die acht 20-GiB-Testdatenträger `vdisk2`–`vdisk9` für den Neuaufbau freigegeben. Die vorhandenen Inhalte dieser Datenträger sind entbehrliche Labordaten. Systemplatte `vdisk1`, Entwicklungs-VM und Unraid-Host sind außerhalb des Formatierumfangs. Die früheren Nachweise bleiben erhalten und werden nicht als Wiederholung auf dem neuen Set gezählt. Keine Änderung eines Produktprofils oder Engine-Pins.

Die Gerätenamen hatten sich beim Neustart verschoben. Vor dem ersten Schreiben und erneut vor jedem Eingriff wurden stabile Virtio-Seriennummer, Kapazität, LUKS-Identität und fehlende Benutzung abgeglichen. Der Mapper wurde anhand seines einzigen Sysfs-Backing-Devices geprüft; kein Vertrauen in einen möglicherweise noch nicht aktualisierten `lsblk`-Elternwert. Neuformatierung bedeutet neue LUKS2-Container mit neuem Schlüsselmaterial und frische XFS-Dateisysteme; kein Nachweis einer vollständigen Bitüberschreibung der virtuellen Datenträger. Der verwendete Laborschlüssel bleibt außerhalb des Repositorys.

## Verifizierter Ausgangspunkt

- Acht unterschiedliche leere XFS-Mounts unter `/mnt/ubos-ap36-clean/s0` bis `s7`, auf acht neu angelegten LUKS2-Containern. Die UUIDs des vorherigen Layouts wurden nicht übernommen. Mounts und Mapper zeigen auf die erwarteten acht Datenträger.
- Fest gepinnte Binärdateien vor Ort per SHA-256 geprüft: RustFS 1.0.5 `316894c467167288384c0a8512deba4b7d5be0adc301670d29c79730c5029198`, restic `0196ad084c189da99b47cc6dfab3a738d5196949864034851faa86d0b233800e`.
- Neues Set auf `127.0.0.1:9112` per TLS mit geprüfter Labor-CA; Admin-Status ein Set, acht von acht online, EC:2. Eigene Buckets `ap36clean-probe` und `ap36clean-restic` und frisches restic-Repository.
- S3 PUT/GET: neue 8-MiB-Probe bytegleich per SHA-256. `restic check --read-data` bestanden. Der frische Baseline-Snapshot `3c0e80ec` restaurierte neun reguläre Dateien byteidentisch in ein neues Ziel; Modus, mtime und Symlinkziel stimmten. Zugriff mit falschem restic-Passwort wurde verweigert.
- IAM-Format-Shard sowie `.metadata.bin` für beide Buckets waren im Ausgangszustand auf jeder der acht Positionen vorhanden. Set-Positionen zusätzlich über `xl.this` und die Übereinstimmung der Set-UUID-Liste geprüft. Damit hat ein später fehlender Shard eine positive Vergleichsbasis.

## Abnahmegrenzen

Die bisherigen [virtuellen Nachweise](2026-11-17-restore-8disk-matrix.md) behalten ihren eigenen Umfang. Ein vollständiger Heal wird nur mit getrennten Prüfwerten für beide Ersatzpositionen erfasst. `completed`, 8/8 online und ein lesbarer Snapshot allein reichen nicht. Ein VM-Neustart und physisches Abziehen oder Ausfallen einer Platte sind getrennte Ereignisse; erneutes LUKS2-/XFS-Formatieren einer virtuellen Platte ist kein physischer Ausfall. Die Snapshot-Commit-Probe aus dem [älteren Laborlauf](2026-11-14-rustfs-8disk-set.md) ist kein Beleg für den separaten nativen Jobcommit. Die physische Abnahme und die Ende-zu-Ende-Gates #33/#34 werden nicht durch diesen Laboraufbau geschlossen.
