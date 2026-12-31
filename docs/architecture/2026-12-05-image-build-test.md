# AP19: Testimage-Bau und UEFI-Bootnachweis (#72, Kriterium 3, USB-Profil)

5. Dezember 2026. `scripts/image/build-image.sh <rpm-dir> <image.raw>` baut aus dem gesperrten Rocky-10.3-Satz (`deploy/appliance/bundle-lock-rocky-10.3.json`, 188 RPMs) ein GPT-Image: EFI 512 MiB, Slot A und B je 4 GiB (XFS), Dienste (Rest, XFS). Das Skript läuft nur als root auf einem Laborhost, in einem privaten Mount-Namespace, und löscht beim Aufräumen nie über Mountgrenzen.

Seit dem 31. Dezember 2026 sind es 171 RPMs, installiert mit `--nodeps` und genauer Prüfung der offenen Anforderungen ([Kleinerer Paketsatz](2026-12-31-image-package-set.md)).

## Nachweis (Laborhost .68, qemu-kvm 10.1.0, edk2-ovmf 20260221)

- Bau 28 s, Image 12 GiB sparse, rund 1 GB belegt. Vor dem Bau prüft das Skript Namen, Größe und SHA-256 jeder Datei gegen die Lockdatei (zusätzliche oder verfälschte Pakete werden abgelehnt).
- UEFI-Start in qemu (`-cpu host`, OVMF): nach etwa 12 s steht `UBOS-IMAGE-BOOT-OK slot=A services=/dev/vda4` auf der seriellen Konsole, ohne `[FAILED]`-Zeile bis zum Login. Derselbe Start mit Secure Boot (edk2-Standardschlüssel) gelingt, der Kernel meldet „Secure boot enabled“. Die Meldung belegt zugleich, dass der Dienstebereich (Partition 4) eingehängt wurde.

## Härtung (Stand 5. Dezember 2026, Laborhost .68)

Das Skript erzwingt SELinux (Policy `selinux-policy-targeted` im Paketsatz, `setfiles` über Root- und Dienste-Dateisystem, Kernelzeile `selinux=1 enforcing=1`), sperrt root (`!*`), setzt eine nftables-Firewall (Eingehendes verboten außer Loopback, Antworten, begrenztes Ping, nötiges ICMPv6, DHCPv6) und lässt sshd aus. Nur mit `sudo UBOS_IMAGE_SSH_KEY=<pub-Datei> build-image.sh …` (Labor) ist sshd an, nur mit Schlüssel, ohne Passwort, und TCP 22 offen. `systemd.ssh_auto=no` schaltet die Sockets des `systemd-ssh-generator` ab. Außerdem läuft `authselect select local`, weil sonst jede Anmeldung scheitert (PAM-Stapel entstehen nur im übersprungenen Paketskript).

Nachweis (qemu/OVMF, kein Netz nach außen, SSH-Port nur an 127.0.0.1): Die Konsole zeigt `UBOS-IMAGE-HARDENING selinux=Enforcing rootpw=L nft_input_drop=1 sshd=inactive sshsockets=0 svclabel=var_t`, keine `avc: denied`, kein `[FAILED]`, keine fehlgeschlagenen Units. Im Labor-Image klappt SSH als root nur mit Schlüssel, ohne Schlüssel und für andere Benutzer wird abgelehnt, von außen lauscht nur TCP 22.

## Grenzen (nicht belegt)

- Testimage, kein Produktimage. **Noch offen vor einem Einsatz**, alles Dateien, die nur Paketskripte erzeugen: `/etc/crypto-policies/config` und `back-ends` fehlen (SSH/TLS ohne Rocky-Kryptorichtlinie; Vorschlag `update-crypto-policies`), der CA-Vertrauensspeicher unter `/etc/pki/ca-trust/extracted` fehlt teilweise (Vorschlag `update-ca-trust`), `/etc/gai.conf` und `/etc/alternatives.admindir` fehlen. SSH bietet noch GSSAPI an. Aktivierte Units, die zu prüfen sind: `fwupd-refresh.timer`, `NetworkManager-wait-online`, `rpmdb-migrate`, `rpmdb-rebuild`.
- Paketskripte laufen nicht (`--noscripts`); nachgezogen sind nur `systemd-sysusers`, `rpm --restore -a`, `authselect`, Presets, `depmod`, `dracut`. RPM meldet beim Bau `NOKEY`; die Echtheit hängt dort am SHA-256-Vergleich mit der Lockdatei, die Signaturen prüft `urbackupos-check appliance-bundle-signatures`.
- `slot=A` ist fester Text; belegt ist der Slot nur durch `root=UUID` in der `grub.cfg`. Slot B ist leer, Update/Rollback und Bootloader-Umschalten sind nicht getestet (siehe `2026-12-05-ab-update-rollback.md`).
- Der Dienstebereich ist unverschlüsseltes XFS; LUKS2 folgt über `urbackupos-storage`.
- Der Bau scheiterte einmal, weil `/dev/loop0p1` noch fehlte; das Skript wartet jetzt (`udevadm settle`). Nicht als behoben bewiesen.
- Nicht geprüft: SSD-Profil ohne Stick, Netzwerk nach außen, Neustart des Images, echte Hardware, Referenzstick (Kriterium 4).
