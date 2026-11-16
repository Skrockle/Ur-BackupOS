# Nativer restic-Vorlauf auf der Test-Appliance

Am 16. November 2026 wurde der vorhandene `TestNativeResticBackupRestore` aus Repositorybasis `cab6594434171c7c593a65ccbd4b6cf9a96e22ce` auf **ur-backupos-dev / 192.168.1.173** als unprivilegierter Benutzer ausgeführt. AP04 [#7](https://git.gozdzik.online/Justus/Ur-BackupOS/issues/7); REQ-DATA-001/002/003, REQ-RESTORE-001/002, REQ-OPS-004; SEC-003/007–012/016/018/020/021. [Arbeitsplan](../superpowers/plans/2026-11-16-appliance-native-restic.md), [bereinigter Bericht](evidence/2026-11-16-restic-appliance-vm.json).

Rocky Linux 10.2, Linux 6.12.0-211.68.1.el10_2.x86_64, KVM, SELinux Enforcing. Der ED25519-SSH-Hostfingerprint stimmte mit dem früher dokumentierten Wert überein. Der Test lief in einem neu angelegten privaten Verzeichnis auf dem XFS-Home-Dateisystem. Die acht bereits eingebundenen, verschlüsselten virtuellen Datenplatten wurden dabei nicht als Testziel verwendet oder verändert. Testdaten und Repositories waren ausschließlich synthetisch. Keine Dienste, Mounts, Blockgeräte oder vorhandenen Repositories verändert.

Die restic-Engine 0.19.1 ubos.1 wurde aus dem gepinnten Quellarchiv mit Go 1.27.3 und dem bestehenden Buildprofil reproduziert; Archiv-SHA256 `bb9b1a19040744d26d8a79be029d4e6b189c45ccc9d8831d7fe367d3c33df725`, ausführbarer Engine-SHA256 `0196ad084c189da99b47cc6dfab3a738d5196949864034851faa86d0b233800e`. Das mit Go 1.27.4 erstellte Linux/amd64-Testprogramm hatte SHA256 `32890c1dd80b5f90eeb83e69340a06fd5d07778d5c9ff86f75cf7f0115e3bac4`; beide Dateien wurden auf dem Ziel vor Start erneut gehasht. Keine neue Engine auf der Appliance installiert.

## Tatsächliches Ergebnis

Der native Test bestand in 15,48 Sekunden. Der synthetische Satz umfasste 262 Dateien, 264 manifeste Einträge und 40.257.114 logische Bytes. Beim unveränderten zweiten Backup wurden keine neuen Datenblöcke oder Bauminhalte hinzugefügt; das Repository wuchs um 468 Byte. Nach Änderung von 512 KiB einer Datei meldete restic eine geänderte Datei und 1.935.947 zusätzliche Repositorydateibytes. Die restic-Kennzahl `data_added` umfasst Daten **und** Bauminhalte und ist keine Messung physischer Blockbelegung oder Netzwerkübertragung.

Erster und geänderter Stand wurden bei abwesendem ursprünglichem Quellpfad getrennt restauriert. SHA-256, Größe, Typ, Modus, mtime, user-xattr, Hardlinks und Symlinks stimmten bei allen 264 Einträgen überein. Falscher Schlüssel lieferte Exit 12 ohne restaurierte Daten; fehlendes Repository Exit 10 und unlesbare Quelle Exit 3. Ein exklusiver nativer Check kollidierte mit einem laufenden Backup-Lock (Exit 11); nach tatsächlichem Prozessgruppenabbruch und Wait entstand kein neuer Snapshot. Der Test verwendete erst danach normales stale-only `unlock`. Vollständiger `check --read-data` bestand; eine beschädigte Kopie wurde erkannt und das unveränderte Originalrepository bestand erneut.

Die eigenen Testfixtures wurden vom Test entfernt. Nach Sicherung des Berichts wurde auch das für diesen Lauf neu erstellte Übertragungsverzeichnis nach Eigentümer-, Typ- und Inhaltsprüfung entfernt. Bei Hostabbruch oder SIGKILL ist eine solche Bereinigung nicht garantiert.

## Grenzen

Lokales Repository auf der System-/Home-Platte: kein RustFS-/S3-/TLS-/Append-only-Nachweis, keine Nutzung des Acht-Platten-Sets und kein physischer Datenträger- oder Stromausfalltest. Keine Quellread-, Netzwerkbyte- oder physische Belegungsmessung; keine vollständige ACL-/Fremdeigentümer-/Plattformmatrix, Prüfung voller Medien, produktiver Agentenlauf oder allgemeine Backupbereitschaft. Die Messungen sind keine Leistungsgarantie. AP04 und Beta bleiben offen; insbesondere bleibt die in #35 dokumentierte Überschreibbarkeit der aktuellen S3-Objektversion ein Blocker.
