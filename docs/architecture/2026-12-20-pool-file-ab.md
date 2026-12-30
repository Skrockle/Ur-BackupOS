# AP19/AP20: Pooldefinition im Dienstbereich statt crypttab/fstab (#33, #73)

## Kontext und Status

- 20. Dezember 2026, Projektentwicklung (Claude im Auftrag von Justus). Status: vorläufig entschieden. Justus hat am 20.12. beide Folgeschritte beauftragt („Beides“): Startpasswort und Übernahme der Plattenzuordnung beim A/B-Update.
- Problem: Seit dem [Pool im Image](2026-12-20-pool-create-rustfs.md) schreibt der Pool-Helfer acht Zeilen in `/etc/crypttab` und `/etc/fstab` des laufenden Systemslots. Ein [A/B-Update](2026-12-05-ab-update-rollback.md) installiert einen frischen Slot aus dem signierten Image; dort fehlen diese Zeilen, der Pool käme nach dem Wechsel nicht zurück. Zusätzlich entsperrt systemd alle Slots gleichzeitig (Argon2: im Labor bis 44 s auf 2 vCPU, Speicherlast × 8).
- Betroffen: `storageprov.PersistBoot` (neue Option `PoolFile`), `storageprov.OpenPool`/`ReadPoolFile` (neu), `urbackupos-storage pool-open` (neu), `urbackupos-pool` (neues optionales Argument), Units `urbackupos-pool-open.service` (neu), `rustfs.service`, `urbackupos-pool.service`, tmpfiles, `build-image.sh`.

## Optionen und Entscheidung

1. Beim Update `crypttab`/`fstab` in den neuen Slot kopieren: verworfen. Der Slotinhalt wird gegen den signierten Digest geprüft; nachträgliches Ändern macht die Prüfung wertlos, und ein Fehler beim Kopieren fällt erst nach dem Neustart auf.
2. `/etc/crypttab` als Verweis in den Dienstbereich: geht nicht, die systemd-Generatoren lesen `crypttab` vor dem Einhängen von `/srv/ubos`.
3. **Pooldatei im Dienstbereich** (gewählt): Der Pool-Helfer schreibt auf der Appliance `/srv/ubos/pool/pool.json` (root, 0600, Format `urbackupos-pool-v1`: Slot, Seriennummer, LUKS-UUID) statt `crypttab`/`fstab`. `urbackupos-pool-open.service` öffnet nach dem Einhängen von `/srv/ubos` die Slots nacheinander mit den Schlüsseln aus `/srv/ubos/keys` und hängt sie unter `/mnt/ubos-pool/sN` ein. Der Systemslot enthält keine pool-spezifischen Daten mehr; beide Slots finden denselben Pool.

Verhalten von `pool-open`:

- Strenge Pooldatei (privat, reguläre Datei, kein Verweis, eindeutige Slots und UUIDs, keine unbekannten Felder).
- Ein Slot wird über seine LUKS-UUID gefunden (genau einmal, ganze Platte). Bereits offen und richtig eingehängt: nichts tun. Offen unter anderem Namen oder anderswo eingehängt: Fehler für diesen Slot, nichts ändern.
- Nie formatieren, schließen oder aushängen. Fehlende Platte, fehlender oder zu offener Schlüssel, fehlgeschlagenes Öffnen: dieser Slot fehlt, die anderen werden trotzdem geöffnet; Rückgabe ungleich 0 mit den fehlenden Slots.
- Bei Fehler neuer Versuch alle 30 s (späte Platten). Nach Erfolg startet die Unit `rustfs.service`; RustFS startet mit allen acht Slots, nach einer Minute auch mit sechs oder sieben Platten und geschützten leeren Plätzen.

Das Labor (.173) bleibt bei `crypttab`/`fstab` (Drop-in ohne Pooldatei-Argument); dort gilt der verlängerte Mount-Timeout von 5 min.

## Verpflichtende Sicherheitsbewertung

1. Schutzgüter: Backupdaten, LUKS-Schlüssel, Verfügbarkeit des Pools nach Update und Neustart.
2. Vertrauensgrenzen: Die Pooldatei schreibt nur der Root-Helfer nach eigener Prüfung gegen den Blockgerätebaum; der Serverbenutzer hat keinen Zugriff auf `/srv/ubos/pool` und `/srv/ubos/keys`. `pool-open` vertraut der Datei nur für die Zuordnung Slot ↔ UUID; geöffnet wird nur mit dem Schlüssel genau dieses Slots.
3. Angreifer/Fehler: Untergeschobene Platte mit gleicher Seriennummer → unbeachtet, maßgeblich ist die LUKS-UUID, und ohne passenden Schlüssel öffnet sie nicht. Manipulierte Pooldatei (nur root) → höchstens falsche Zuordnung, nie Formatierung. Beschädigte Datei → kein Slot wird geöffnet, Fehler im Journal. Platte fällt aus → übrige Slots werden geöffnet, bei höchstens zwei fehlenden Platten startet RustFS mit geschützten leeren Plätzen, sonst bleibt es aus.
4. Rechte und Secrets: root, keine neuen Secrets; Schlüssel werden nur als Pfad an `cryptsetup` übergeben.
5. Datenerhalt: Keine löschende Aktion im Startpfad.
6. Wiederherstellung: Pooldatei verloren → aus dem Blockgerätebaum und dem Rettungsbündel rekonstruierbar (Werkzeug offen); bis dahin bleibt der Pool zu, Daten unverändert.
7. Gegenmaßnahmen und Alternativen: siehe Optionen.
8. Restrisiken: Dienstbereich noch unverschlüsselt (Schlüssel neben der Pooldatei). Kein Werkzeug zum Neuschreiben einer verlorenen Pooldatei. Echter A/B-Wechsel mit Bootloader noch nicht im Labor erprobt. Keine Betriebsfreigabe.

## Nachweis und Freigabe

- `internal/storageprov/poolfile_test.go`: Pooldatei statt `crypttab`/`fstab` ohne systemd-Neuladen, privat; acht Slots nacheinander geöffnet, zweiter Lauf ändert nichts; fehlende Platte, zu offener Schlüssel und anderswo eingehängter Slot werden gemeldet, die übrigen geöffnet, nie formatiert oder ausgehängt; strenge Datei (Rechte, doppelte UUID, Format, Zusatzfeld, Verweis).
- Laborlauf (qemu, acht leere Platten, Neustarts, Bootmarke `pool_open` und `crypttab_bytes` unverändert): in #33.

Geändert am 27. Dezember 2026: [Start mit fehlenden Platten](2026-12-27-pool-degraded-start.md).

Geändert am 30. Dezember 2026: Größe, Parität und nötige Platten folgen der [gespeicherten Aufteilung](2026-12-30-pool-geometry.md); die Zahlen hier gelten für den Achterpool.
