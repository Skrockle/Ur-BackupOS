# AP19: Datenpool anlegen und RustFS-Dienst im Image (#33, #17)

## Kontext und Status

- 20. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Justus hat am 20.12. den Schritt „RustFS-Dienst und Datenpool im Image“ freigegeben („los geht“).
- Problem: Nach der [Ersteinrichtung](2026-12-20-appliance-first-start.md) antwortet die Weboberfläche, aber das Image hat keine Speicher-Engine. Die Poolseite konnte bisher nur einen bestehenden Pool [neu aufsetzen](2026-12-05-pool-reset.md), nicht leere Platten erstmals einrichten. Der Pool-Helfer erwartet `rustfs.service`, das Labor nutzt `ubos-lab-rustfs.service`.
- Betroffen: `storageprov.Create` und `storageprov.InitRustFS` (neu), `urbackupos-pool` (Aktion `create`), `urbackupos-storage rustfs-init` (neu), Poolseite `/admin/storage/pool/create`, Units `rustfs.service` (neu), `urbackupos-pool.service`, `urbackupos-setup.service`, tmpfiles, `appliance-init`, `build-image.sh`.

## Optionen und Entscheidung

Pool anlegen:

1. **Über die Konsole wie beim Neuaufsetzen** (gewählt): Die Seite plant aus `lsblk` (nur lesen). Nur wenn genau acht Datenträger leer sind (kein LUKS, keine Partition, kein Dateisystem) und noch kein Pool existiert, erscheint das Formular. Bestätigung mit der Phrase `POOL ANLEGEN` und dem Plan-Digest; der Server schreibt nur eine Anfrage in seinen Spool. Der Root-Helfer `urbackupos-pool` prüft Phrase, acht Ziele s0–s7 in Reihenfolge, Digest gegen einen frischen Plan und dass alle Platten leer sind, dann LUKS2+XFS, `crypttab`/`fstab` (verwalteter Block, `nofail`), Start von `rustfs.service` und das Rettungsbündel.
2. Automatisch beim Erststart alle leeren Platten formatieren: verworfen, weil eine falsch erkannte Platte (z. B. ein angesteckter USB-Datenträger) ohne Zutun gelöscht würde.
3. Nur per Shell (`urbackupos-storage apply`): verworfen, auf der Appliance gibt es keine Shell.

RustFS-Dienst:

- Unit heißt im Produkt `rustfs.service` (fester Name im Pool-Helfer). Programm `/usr/libexec/urbackupos/rustfs` aus der Nutzlast (nur bei exaktem Pin). Nur `127.0.0.1:9120` mit TLS, Konsole aus, EC:2 über acht Laufwerke.
- Prüfung aller acht Slots vor dem Start (`pool-ready`): eingehängte Platte oder geschützter Platzhalter, höchstens zwei Platzhalter. Vor dem Anlegen wird der Dienst übersprungen, nicht als Fehler gemeldet. Der Helfer startet ihn nach dem Anlegen.
- Erstausstattung im `ExecStartPre`: `urbackupos-storage rustfs-init /srv/ubos/rustfs /srv/ubos/rustfs-ca.pem` erzeugt einmalig Zugangsdaten (`credentials.env`, `maintenance.key`), eine eigene CA und ein Serverzertifikat für `127.0.0.1`/`localhost` (zehn Jahre; der CA-Schlüssel wird verworfen) und veröffentlicht nur das CA-Zertifikat. Ein unvollständiges Verzeichnis wird verweigert statt überschrieben.
- Start über `urbackupos-storage rustfs-run /srv/ubos/rustfs server …`: liest den Wartungszugang (0600, Verzeichnis 0700, `.complete` nötig), ersetzt geerbte `RUSTFS_ACCESS_KEY`/`RUSTFS_SECRET_KEY` und startet per `exec` nur `/usr/libexec/urbackupos/rustfs`. Kein `EnvironmentFile`: Im ersten Laborlauf durfte systemd (`init_t`) die Datei im Dienstbereich (`var_t`) unter SELinux nicht lesen (AVC), und mit `-` wäre RustFS still mit seinen eingebauten Standardzugangsdaten gestartet. Fehlen oder Fehler der Zugangsdaten verhindern jetzt den Start.
- Das Labor (.173) behält `ubos-lab-rustfs.service` und setzt den Namen per Drop-in für `urbackupos-pool.service`.

Ablage (Dienstbereich `/srv/ubos`, überlebt den Slotwechsel): LUKS-Schlüssel `/srv/ubos/keys` (root, 0700), Rettungsbündel `/srv/ubos/rescue` (root, 0700), RustFS-Material `/srv/ubos/rustfs` (root, 0700). Empfänger des Rettungsbündels ist der Wiederherstellungsschlüssel der Ersteinrichtung: `appliance-init` legt dessen öffentlichen Teil ab, `urbackupos-setup.service` kopiert ihn root-eigen nach `/srv/ubos/rescue/recipient.txt`.

Das Image aktiviert `urbackupos-pool.path` und `rustfs.service`. `appliance-init` schaltet die Poolseite ein (`storage_disk_observation`, `pool_spool_dir`, `pool_mount_root`).

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Backupdaten auf den Datenplatten, LUKS-Schlüssel, Engine-Zugangsdaten, Rettungsbündel.
2. Vertrauensgrenzen: Weboberfläche (Administrator mit TOTP) → Spool des Serverbenutzers → Root-Helfer. Der Helfer vertraut dem Server nicht: Er plant selbst neu und vergleicht den Digest, er formatiert nur leere Platten und nur, wenn kein Pool besteht. Der Empfänger des Bündels liegt root-eigen; der Serverbenutzer kann ihn nicht austauschen. RustFS hört nur auf Loopback.
3. Angreifer/Fehler: Übernommenes Administratorkonto → kann leere Platten einrichten, aber keine Daten löschen (Neuaufsetzen bleibt eigene Phrase). Platte mit Inhalt im Plan → kein Formular, Helfer verweigert. Plattentausch zwischen Planen und Ausführen → Digest passt nicht, Abbruch ohne Änderung. Abbruch mitten im Lauf → Status zeigt den Schritt; ein zweiter Versuch verweigert, weil die Platten nicht mehr leer sind (Neuaufsetzen nötig, keine automatische Löschung). Weniger als sechs Platten eingehängt oder ein leerer Platz ohne geschützten Platzhalter → RustFS startet nicht.
4. Rechte und Secrets: Helfer und RustFS laufen als root (Plattenzugriff, root-eigene XFS-Slots). Zugangsdaten und Schlüssel 0600 in 0700-Verzeichnissen, nie im Journal, nicht in der Konsole. Die Konsole liest Engine-Zahlen später nur über ein Nur-Lese-Konto.
5. Datenerhalt: Beim Anlegen sind die Platten leer; bestehende Daten werden nie angefasst.
6. Wiederherstellung: Rettungsbündel (LUKS-Header und -Schlüssel, an den Papier-Wiederherstellungsschlüssel verschlüsselt) unter `/srv/ubos/rescue`; es muss vom Gerät weg gesichert werden. Verlust des Dienstbereichs ohne Bündel = Verlust der Daten.
7. Gegenmaßnahmen und Alternativen: siehe Optionen.
8. Restrisiken: Schlüssel liegen auf dem noch unverschlüsselten Dienstbereich (LUKS für `/srv/ubos` offen). `crypttab`/`fstab` lagen in `/etc` des aktiven Slots; abgelöst durch die [Pooldatei im Dienstbereich](2026-12-20-pool-file-ab.md). RustFS läuft als root (eigener Benutzer offen). Bündel nur lokal, Export auf ein anderes Gerät offen. Quota-Helfer noch nicht in der Nutzlast. Paralleles Entsperren mit Argon2 kostet beim Start pro Slot Rechenzeit und Speicher; bei schwacher Hardware (z. B. Q905) messen, ob für die zufälligen Schlüsseldateien eine leichtere Schlüsselableitung oder serielles Entsperren nötig ist (eigene Entscheidung). Keine Betriebsfreigabe.

## Nachweis und Freigabe

- Tests: `internal/storageprov/create_test.go` (nur leere Platten, genau acht Ziele, Digest, bestehender Pool verweigert, Schritte), `internal/storageprov/rustfsinit_test.go` (einmalig, Rechte, unvollständig verweigert, Zertifikat für Loopback), `cmd/urbackupos-pool/main_test.go` (eigene Phrase, acht Ziele), `internal/server/browser_poolcreate_test.go` (Formular nur bei acht leeren Platten, 409 bei falscher Phrase/Digest), `cmd/urbackupos-server/applianceinit_test.go` (Poolseite konfiguriert, Empfänger abgelegt).
- `RustFSCredentials`/`rustfs-run`: fehlende, unvollständige, zu offene, verlinkte oder fehlerhafte Zugangsdaten verweigern den Start; geerbte Standardzugangsdaten werden ersetzt.
- Laborlauf (qemu auf der .68 mit acht leeren virtio-Platten): erster Lauf am 20.12. auf 579674f: Poolanlage im Web, Rettungsbündel, acht Slots nach Neustart in Ordnung; AVC beim Lesen von `credentials.env` durch systemd führte zur Startänderung oben. Zweiter Lauf auf a548f5d: 0 AVC, aber nach Neustart nur 3–4 von 8 Slots eingehängt. Alle acht Slots entsperren beim Booten parallel (Argon2) und brauchten auf 2 vCPU 29–44 s; der Mount-Timeout von 30 s lief ab, `rustfs.service` scheiterte an der Abhängigkeit. Korrektur: `x-systemd.device-timeout=5min` für die Slot-Mounts in `fstab` (nur `rustfs.service` wartet, `nofail` hält den Systemstart unabhängig). Wiederholung und Bericht in #33.

Geändert am 27. Dezember 2026: [Start mit fehlenden Platten](2026-12-27-pool-degraded-start.md). Vorher startete RustFS nur mit allen acht eingehängten Slots.

Geändert am 30. Dezember 2026: Größe, Parität und nötige Platten folgen der [gespeicherten Aufteilung](2026-12-30-pool-geometry.md); die Zahlen hier gelten für den Achterpool.
