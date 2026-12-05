# AP19: Testimage-Bau und UEFI-Bootnachweis (#72, Kriterium 3, USB-Profil)

5. Dezember 2026. `scripts/image/build-image.sh <rpm-dir> <image.raw>` baut aus dem gesperrten Rocky-10.3-Satz (`deploy/appliance/bundle-lock-rocky-10.3.json`, 188 RPMs) ein GPT-Image: EFI 512 MiB, Slot A und B je 4 GiB (XFS), Dienste (Rest, XFS). Das Skript läuft nur als root auf einem Laborhost, in einem privaten Mount-Namespace, und löscht beim Aufräumen nie über Mountgrenzen.

## Nachweis (Laborhost .68, qemu-kvm 10.1.0, edk2-ovmf 20260221)

- Bau 28 s, Image 12 GiB sparse, rund 1 GB belegt. Vor dem Bau prüft das Skript Namen, Größe und SHA-256 jeder Datei gegen die Lockdatei (zusätzliche oder verfälschte Pakete werden abgelehnt).
- UEFI-Start in qemu (`-cpu host`, OVMF): nach etwa 12 s steht `UBOS-IMAGE-BOOT-OK slot=A services=/dev/vda4` auf der seriellen Konsole, ohne `[FAILED]`-Zeile bis zum Login. Derselbe Start mit Secure Boot (edk2-Standardschlüssel) gelingt, der Kernel meldet „Secure boot enabled“. Die Meldung belegt zugleich, dass der Dienstebereich (Partition 4) eingehängt wurde.

## Grenzen (nicht belegt)

- Testimage, kein Produktimage: kein SELinux (keine Policy im Paketsatz), root ohne Passwort, sshd und NetworkManager aktiv (durch `preset-all`), keine Firewall. Nicht in ein Netz hängen.
- Paketskripte laufen nicht (`--noscripts`); nachgezogen sind nur `systemd-sysusers`, `rpm --restore -a`, Presets, `depmod`, `dracut`. Es fehlt z. B. die Gruppe `utempter`. RPM meldet beim Bau `NOKEY`; die Echtheit hängt dort am SHA-256-Vergleich mit der Lockdatei, die Signaturen prüft `urbackupos-check appliance-bundle-signatures`.
- `slot=A` ist fester Text; belegt ist der Slot nur durch `root=UUID` in der `grub.cfg`. Slot B ist leer, Update/Rollback und Bootloader-Umschalten sind nicht getestet (siehe `2026-12-05-ab-update-rollback.md`).
- Der Dienstebereich ist unverschlüsseltes XFS; LUKS2 folgt über `urbackupos-storage`.
- Nicht geprüft: SSD-Profil ohne Stick, Netzwerk, Neustart, echte Hardware, Referenzstick (Kriterium 4).
