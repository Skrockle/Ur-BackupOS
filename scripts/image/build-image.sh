#!/usr/bin/env bash
# Baut ein UEFI-Testimage (GPT: EFI, Slot A, Slot B, Dienste) aus dem gesperrten
# Rocky-Paketsatz. Nur fuer Laborhosts, laeuft als root, fasst ausschliesslich
# die angegebene Imagedatei und ein eigenes Arbeitsverzeichnis an.
#
#   build-image.sh <rpm-verzeichnis> <image.raw> [groesse, Standard 12G]
#
# Das Verzeichnis muss exakt den Satz aus deploy/appliance/bundle-lock-*.json
# enthalten (vorher mit rocky_bundle_fetch.py --closure geholt und geprueft).
set -euo pipefail

rpms=${1:?rpm-verzeichnis}
image=${2:?image.raw}
size=${3:-12G}
[ "$(id -u)" = 0 ] || { echo "muss als root laufen" >&2; exit 1; }
# Eigener Mount-Namespace: nichts, was hier gemountet wird, erreicht den Host
# (sonst propagiert das devpts im gebundenen /dev auf das Host-/dev/pts).
[ -n "${UBOS_IMAGE_NS:-}" ] || exec env UBOS_IMAGE_NS=1 unshare --mount --propagation private -- "$BASH" "$0" "$@"
[ -d "$rpms" ] || { echo "kein Verzeichnis: $rpms" >&2; exit 1; }
[ ! -e "$image" ] || { echo "Image existiert schon: $image" >&2; exit 1; }
case "$image" in /dev/*) echo "keine Geraetedatei als Ziel" >&2; exit 1;; esac

# Der Satz muss exakt der Lockdatei entsprechen (Namen, Groesse, SHA-256, nichts dazu).
lock=$(dirname -- "$0")/../../deploy/appliance/bundle-lock-rocky-10.3.json
python3 -I - "$lock" "$rpms" <<'CHECK'
import hashlib, json, os, sys
want = {"%s-%s.%s.rpm" % (p["name"], p["version"], p["arch"]): p
        for p in json.load(open(sys.argv[1]))["packages"]}
have = set(os.listdir(sys.argv[2]))
if have != set(want):
    sys.exit("Paketsatz weicht von der Lockdatei ab: fehlt %s, zuviel %s"
             % (sorted(set(want) - have), sorted(have - set(want))))
for name, p in want.items():
    path = os.path.join(sys.argv[2], name)
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    if os.path.getsize(path) != p["bytes"] or h.hexdigest() != p["sha256"]:
        sys.exit("Paket passt nicht zur Lockdatei: " + name)
CHECK

work=$(mktemp -d /var/tmp/ubos-image.XXXXXX)
loop=""
cleanup() {
  set +e
  for m in dev/pts dev sys proc boot/efi ""; do mountpoint -q "$work/root/$m" 2>/dev/null && umount "$work/root/$m"; done
  [ -n "$loop" ] && losetup -d "$loop"
  # Nie ueber Mountgrenzen loeschen: ein haengengebliebenes /dev bliebe unberuehrt.
  rm -rf --one-file-system "$work"
}
trap cleanup EXIT

truncate -s "$size" "$image"
# 1 MiB Ausrichtung: EFI 512 MiB, Slot A/B je 4 GiB, Rest Dienste.
parted -s "$image" mklabel gpt \
  mkpart ESP fat32 1MiB 513MiB set 1 esp on \
  mkpart slotA xfs 513MiB 4609MiB \
  mkpart slotB xfs 4609MiB 8705MiB \
  mkpart services xfs 8705MiB 100%
loop=$(losetup --find --show --partscan "$image")
mkfs.vfat -F32 -n UBOS-EFI "${loop}p1" >/dev/null
mkfs.xfs -q -L ubos-slot-a "${loop}p2"
mkfs.xfs -q -L ubos-slot-b "${loop}p3"
mkfs.xfs -q -L ubos-svc "${loop}p4"

root=$work/root
mkdir -p "$root"
mount "${loop}p2" "$root"
mkdir -p "$root"/{proc,sys,dev/pts,boot/efi}
mount "${loop}p1" "$root/boot/efi"

# Pakete ohne Skripte installieren (Abhaengigkeiten sind im Satz geprueft).
# Kein "rpm --initdb": das wechselt auf SELinux-Hosts in rpmdb_t und darf hier
# nicht schreiben. "rpm -i" legt die Datenbank selbst an, nur nicht deren Elternpfad.
mkdir -p "$root/usr/lib/sysimage/rpm"
# Ersatz fuer das uebersprungene %pretrans von "filesystem" (usr-merge): sonst legt
# ein frueher entpacktes Paket /lib64 als Verzeichnis an und der Satz bricht ab.
mkdir -p "$root"/usr/{bin,sbin,lib,lib64}
for d in bin sbin lib lib64; do ln -s "usr/$d" "$root/$d"; done
rpm --root "$root" -i --noscripts --notriggers "$rpms"/*.rpm

mount -t proc proc "$root/proc"; mount -t sysfs sys "$root/sys"
mount --bind /dev "$root/dev"; mount -t devpts devpts "$root/dev/pts"

uuid_a=$(blkid -s UUID -o value "${loop}p2")
uuid_esp=$(blkid -s UUID -o value "${loop}p1")
uuid_svc=$(blkid -s UUID -o value "${loop}p4")
kver=$(ls "$root/usr/lib/modules" | sort -V | tail -1)

cat > "$root/etc/fstab" <<FSTAB
UUID=$uuid_a / xfs defaults 0 1
UUID=$uuid_esp /boot/efi vfat umask=0077,shortname=winnt 0 2
UUID=$uuid_svc /srv/ubos xfs defaults,nofail 0 2
FSTAB
mkdir -p "$root/srv/ubos"
echo ubos-appliance > "$root/etc/hostname"
echo 'LANG=C.UTF-8' > "$root/etc/locale.conf"

# Skripte, die wir mit --noscripts uebersprungen haben, nur soweit noetig nachziehen.
chroot "$root" systemd-machine-id-setup
chroot "$root" systemd-sysusers
# Beim Entpacken fehlten die Benutzer noch; Besitzer, Rechte und Capabilities nachziehen.
chroot "$root" rpm --restore -a
# Ohne Paketskripte ist keine Unit aktiviert (u. a. fehlt dbus.service): Presets anwenden.
chroot "$root" systemctl preset-all
chroot "$root" systemd-tmpfiles --create || true
chroot "$root" depmod "$kver"
chroot "$root" dracut --force --no-hostonly --add-drivers "xfs vfat virtio_blk virtio_pci nvme" \
  "/boot/initramfs-$kver.img" "$kver"
cp "$root/usr/lib/modules/$kver/vmlinuz" "$root/boot/vmlinuz-$kver"

# UEFI-Pfad: shim als Fallback-Loader, grub-Konfiguration daneben.
esp=$root/boot/efi/EFI/BOOT
mkdir -p "$esp"
cp "$root"/boot/efi/EFI/rocky/shimx64.efi "$esp/BOOTX64.EFI"
cp "$root"/boot/efi/EFI/rocky/grubx64.efi "$esp/grubx64.efi"
cp "$root"/boot/efi/EFI/rocky/mmx64.efi "$esp/mmx64.efi" 2>/dev/null || true
cat > "$esp/grub.cfg" <<GRUB
set timeout=2
menuentry 'UrBackupOS slot A' {
  search --no-floppy --fs-uuid --set=root $uuid_a
  linux /boot/vmlinuz-$kver root=UUID=$uuid_a ro console=tty0 console=ttyS0,115200 rd.shell=0
  initrd /boot/initramfs-$kver.img
}
GRUB

# Der signierte Rocky-GRUB sucht unter /EFI/rocky; shims fallback.efi startet von dort.
cp "$esp/grub.cfg" "$root/boot/efi/EFI/rocky/grub.cfg"

# Pruefmarke fuer den Bootnachweis: schreibt auf die serielle Konsole.
cat > "$root/etc/systemd/system/ubos-boot-marker.service" <<UNIT
[Unit]
Description=UrBackupOS Bootmarke
After=local-fs.target
RequiresMountsFor=/srv/ubos
[Service]
Type=oneshot
ExecStart=/bin/sh -c 'echo "UBOS-IMAGE-BOOT-OK slot=A services=\$\$(findmnt -no SOURCE /srv/ubos)" > /dev/ttyS0'
[Install]
WantedBy=multi-user.target
UNIT
chroot "$root" systemctl enable ubos-boot-marker.service
chroot "$root" systemctl set-default multi-user.target
# Testimage: kein Passwort, Login nur an der Konsole des Labors.
sed -i 's/^root:[^:]*:/root::/' "$root/etc/shadow"
touch "$root/.autorelabel" 2>/dev/null || true

sync
echo "Image fertig: $image (kernel $kver)"
