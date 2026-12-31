# Kleinerer Paketsatz im Image

31. Dezember 2026. Issues #33, #54, #72. Status: vorläufig entschieden, gilt mit dem Merge. Auslöser: Justus' Frage, ob das Image alle 196 Rocky-Pakete braucht. Betroffen: `deploy/appliance/`, der Imagebau und die Bauteile für den Freigabebau. SEC-018 (festgelegte Paketversionen, Prüfsummen, signierte Releases) gilt unverändert.

## Entscheidung

Der Satz schrumpft von 196 auf 171 Pakete. Alle übrigen Pakete behalten genau ihre bisherige Version. Kernelmodule bleiben vollständig, damit das Image auf unbekannter Hardware startet.

Drei Pakete fehlen bewusst, obwohl ein anderes sie verlangt. Sie stehen mit Grund in `deploy/appliance/packages-omit.txt`:

| Ausgelassen | Verlangt von | Warum verzichtbar |
| --- | --- | --- |
| `python3` | `xfsprogs` | nur für `xfs_protofile` (Vorlagen für `mkfs.xfs -p`); niemand ruft es auf |
| `fwupd` | `shim-x64` | spielt UEFI-Sperrlisten ein; auf der Appliance macht das kein Dienst |
| `os-prober` | `grub2-tools` | sucht fremde Systeme für `grub2-mkconfig`; unsere `grub.cfg` ist fest |

Mit ihnen fällt weg, was nur sie brauchten: `python3-libs`, `python3-pip-wheel`, `mpdecimal`, `gnupg2`, `gpgme`, `libgcrypt`, `libgpg-error`, `libksba`, `libassuan`, `npth`, `tpm2-tools`, `tpm2-tss`, `tpm2-tss-fapi`, `hwdata`, `shared-mime-info`, `libdrm`, `libpciaccess`, `json-glib`, `libxmlb`, `libjcat`, `libusb1`, `polkit-libs`. Statt `glibc-all-langpacks` (19 MB) kommt `glibc-minimal-langpack`; `C.UTF-8` funktioniert weiter.

## Schutz gegen versehentliche Lücken

RPM installiert im Image jetzt mit `--nodeps`, weil drei Anforderungen absichtlich offen sind. Damit dabei nichts anderes unbemerkt fehlt, prüfen zwei Stellen:

- `scripts/rocky_bundle_fetch.py --closure --omit` bricht ab, wenn eine Zeile der Ausnahmeliste nicht mehr passt oder ein ausgelassenes Paket auf anderem Weg doch in den Satz kommt.
- `build-image.sh` lässt RPM im fertigen Slot alle Anforderungen prüfen (`rpm -Va --nofiles`). Die offenen müssen genau die drei aus der Liste sein. Eine mehr oder eine weniger bricht den Bau ab.

## Woher der Bau die Pakete bekommt

Das Bauteile-Release (`UBOS_BUILD_INPUTS`) enthält die 196 alten Pakete als Archiv. Es bleibt, wie es ist. `fetch-inputs.sh` nimmt daraus nur, was in der Lockdatei steht. Was dort fehlt, holt es einzeln aus dem Release `rocky-packages`; die Datei heißt dort `<sha256>.rpm`. So braucht ein Rocky-Update kein neues Archiv.

- `scripts/rocky_packages_publish.py` lädt fehlende Pakete unverändert hoch. Vorher prüft `scripts/image/check-signatures.sh` in einem Container ohne Netz die Rocky-Signatur jedes Pakets. Nach dem Hochladen holt das Skript jede Datei ohne Anmeldung zurück und vergleicht sie. Vorhandene Dateien überschreibt und löscht es nie.
- Das Release ist keine Vertrauensquelle: `build-image.sh` vergleicht jede Datei mit Größe und SHA-256 aus dem Commit. Ein verändertes Release kann den Bau nur scheitern lassen.

**Voraussetzung vor dem Merge:** `glibc-minimal-langpack-2.39-147.el10_3.3` muss in `rocky-packages` liegen. Sonst bricht der nächste Freigabebau beim Holen der Bauteile ab.

## Ergebnis

| | vorher | nachher |
| --- | --- | --- |
| Pakete | 196 | 171 |
| RPM-Dateien | 226 MB | 184 MB |
| Slot, entpackt | 1559 MiB | 1238 MiB |
| Dateien und Verzeichnisse im Slot | 21 901 | 18 437 |
| initramfs | 38,3 MB | 34,6 MB |
| Updatepaket, vollständig | 632 MB | 525 MB |
| Kleines Paket von 0.9.1 auf den neuen Satz | – | 49 MB |

Das kleine Paket ist ohne Codeänderung gemessen; ein echtes Update kommt mit den geänderten Programmen dazu. Neben der Größe zählt, dass weniger Pakete Sicherheitsupdates brauchen: Python, GnuPG und fwupd sind nicht mehr im Image.

## Nachweis

Laborhost, qemu/KVM mit OVMF, SELinux erzwingend, nur Testschlüssel und synthetische Daten:

- Signatur aller 171 Pakete einzeln bestätigt. Testtransaktion offen nur in den drei bekannten Punkten.
- Alle Programme und Bibliotheken im Slot finden ihre Bibliotheken. Suche über alle Dateien nach Verweisen auf entfernte Programme: nur nachladbare TPM-Teile in gnutls und systemd, `xfs_protofile` und die Signierfunktion von RPM. Unsere Programme und Units rufen nichts davon auf.
- Start ohne und mit Secure Boot („Secure boot enabled“): alle Bootmarken, keine fehlgeschlagene Unit. Eine SELinux-Ablehnung (`systemd-tmpfile`, `sys_ptrace`) gibt es gleich im alten Image.
- Gerät mit acht leeren Platten: Ersteinrichtung, Pool, Rechner angebunden, Backup, Wiederherstellung; nach Neustart noch einmal Backup und Wiederherstellung.
- Update von 0.9.1 (alter Satz) mit dem kleinen Paket über die Updateseite: „Update erfolgreich“, Start in Slot B, dort Backup und Wiederherstellung, nach Neustart wieder Slot B und Backup.
- Dauer der Wiederherstellung, ohne Nebenlast verglichen: ein Gerät von 0.9.1 aus demselben Abbild einmal auf den alten und einmal auf den neuen Paketsatz gebracht, beide in Slot B, gleiche Daten (rund 100 MB), je drei Läufe. Alter Satz 71, 68 und 68 Sekunden, neuer Satz 52, 64 und 52 Sekunden. Der neue Satz ist also nicht langsamer; drei Läufe reichen nicht, um ihn schneller zu nennen.
- In einem früheren Versuch war die erste Wiederherstellung nach dem Update nach drei Minuten noch nicht fertig. Ihre Belege zeigen stetigen Fortschritt, und nach dem Ausschalten und Neustart stand sie auf „Abgeschlossen“. Damals liefen auf dem Laborhost Bau und Tests, die Last lag bei 14 auf vier Kernen. Ohne Nebenlast trat das in keinem der sechs Läufe auf.
- Rückfall: neuer Satz vorbereitet und gestartet, im Probestart in Slot B den Strom weggenommen. Das Gerät startete danach in Slot A mit 0.9.1 und meldete „Zur vorherigen Version zurückgekehrt“; Backup und Wiederherstellung liefen dort.
- Bau im Container wie im Freigabelauf, mit Bauteilen aus einem nachgestellten Release: 170 Pakete aus dem alten Archiv, eines einzeln aus `rocky-packages`.
- Automatische Tests für Ausnahmeliste, Auswahl, Hochladen und Zurücklesen, auch mit falscher Prüfsumme, falscher Größe und vorhandener abweichender Datei.

Beim Containerbau fiel ein älterer Fehler auf: Der Rechner liest die Partitionstabelle nach dem Anlegen noch einmal ein, dabei verschwinden die Partitionsknoten kurz, und `mkfs.vfat` scheiterte. Der Bau wartet jetzt, bis alle vier Knoten zwei Sekunden stabil da sind.

**Nicht geprüft:** echte Hardware, der Bau auf dem Runner selbst, das vollständige statt des kleinen Updatepakets auf einem Gerät und ein Update von älteren Versionen als 0.9.1.

## Sicherheitsbewertung

1. **Schutzgüter:** Integrität des Systems und die Fähigkeit zu starten und wiederherzustellen. Backupdaten, Schlüssel und Zustand berührt die Änderung nicht.
2. **Vertrauensgrenzen:** unverändert. Rocky-Signatur beim Aufnehmen, SHA-256 aus dem Commit beim Bauen, unsere Signatur auf dem Gerät. `rocky-packages` liegt vor diesen Prüfungen und gilt als nicht vertrauenswürdig.
3. **Fehler:** Ein Programm könnte ein entferntes Paket erst in einem seltenen Fall brauchen. Dagegen stehen die Suche über alle Dateien und die Gerätetests; ausschließen lässt es sich nicht. Dann hilft der alte Slot, bis das Paket wieder im Satz ist.
4. **Rechte und Secrets:** Hochladen braucht ein Token mit Schreibrecht auf Releases, das nur über die Umgebung kommt.
5. **Datenerhalt und Wiederherstellung:** Backupformat und Rettungswege sind gleich. `gnupg2` nutzte dort nichts.
6. **Verworfen:** Kernelmodule streichen (Risiko auf fremder Hardware), `xfsprogs` oder `shim` selbst umbauen (eigene Pakete ohne Rocky-Signatur), ein neues Archiv je Änderung (über 800 MB für ein einzelnes Paket).
7. **Restrisiko:** Sperrlisten für Secure Boot (dbx) spielt die Appliance nicht ein. Das tat sie vorher auch nicht: Im alten Image lief nur `fwupd-refresh.timer`; er lädt Listen von fwupd.org und spielt nichts ein. Diese tägliche Verbindung nach außen entfällt.
