#!/usr/bin/env bash
# Baut ein UEFI-Testimage (GPT: EFI, Slot A, Slot B, Dienste) aus dem gesperrten
# Rocky-Paketsatz. Nur fuer Laborhosts, laeuft als root, fasst ausschliesslich
# die angegebene Imagedatei und ein eigenes Arbeitsverzeichnis an.
#
#   build-image.sh <rpm-verzeichnis> <image.raw> [groesse, Standard 12G]
#
# Mit UBOS_IMAGE_PAYLOAD=<verzeichnis> kommt das Produkt hinein: die mit
# scripts/appliance_payload.py gebaute und gepruefte Nutzlast (Komponenten,
# optional Engines), Dienstbenutzer, Server-Unit und Helfer-Units (#33).
#
# Mit UBOS_IMAGE_SLOT_OUT=<neues verzeichnis> und UBOS_IMAGE_SLOT_TOOL=<pfad zu
# urbackupos-sysrelease> entsteht zusaetzlich das Slot-Archiv fuer ein Update.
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
# Laborschluessel gleich pruefen, nicht erst am Ende des Baus. Bei sudo muss die
# Variable in der sudo-Zeile stehen: sudo UBOS_IMAGE_SSH_KEY=... build-image.sh ...
if [ -n "${UBOS_IMAGE_SSH_KEY:-}" ]; then
  [ -f "$UBOS_IMAGE_SSH_KEY" ] || { echo "kein Schluessel: $UBOS_IMAGE_SSH_KEY" >&2; exit 1; }
  grep -qE '^(ssh-(ed25519|rsa)|ecdsa-sha2-|sk-)[^ ]* AAAA' "$UBOS_IMAGE_SSH_KEY" \
    && ! grep -q 'PRIVATE KEY' "$UBOS_IMAGE_SSH_KEY" \
    || { echo "kein oeffentlicher SSH-Schluessel: $UBOS_IMAGE_SSH_KEY" >&2; exit 1; }
fi

# Nutzlast gleich pruefen (exakter Dateisatz, Groesse, SHA-256 gegen payload.json).
repo=$(cd "$(dirname -- "$0")/../.." && pwd)
if [ -n "${UBOS_IMAGE_PAYLOAD:-}" ]; then
  case "$UBOS_IMAGE_PAYLOAD" in /*) ;; *) echo "UBOS_IMAGE_PAYLOAD muss absolut sein" >&2; exit 1;; esac
  python3 -I "$repo/scripts/appliance_payload.py" verify "$UBOS_IMAGE_PAYLOAD"
fi

# Der Satz muss exakt der Lockdatei entsprechen (Namen, Groesse, SHA-256, nichts dazu).
lock=$(dirname -- "$0")/../../deploy/appliance/bundle-lock-rocky.json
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
  for m in dev/pts dev sys proc boot/efi srv/ubos ""; do mountpoint -q "$work/root/$m" 2>/dev/null && umount "$work/root/$m"; done
  mountpoint -q "$work/bare" && umount "$work/bare"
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
# udev auf dem Rechner liest die Tabelle nach dem Anlegen noch einmal ein; dabei
# verschwinden die Partitionsknoten kurz. Erst weitermachen, wenn alle vier zwei
# Sekunden lang durchgehend da waren.
if command -v udevadm >/dev/null; then udevadm settle; fi  # fehlt im Baucontainer
steady=0
for _ in $(seq 60); do
  if [ -b "${loop}p1" ] && [ -b "${loop}p2" ] && [ -b "${loop}p3" ] && [ -b "${loop}p4" ]; then steady=$((steady + 1)); else steady=0; fi
  [ $steady -lt 5 ] || break
  sleep 0.5
done
[ $steady -ge 5 ] || { echo "Partitionen von $loop erscheinen nicht" >&2; exit 1; }
mkfs.vfat -F32 -n UBOS-EFI "${loop}p1" >/dev/null
mkfs.xfs -q -L ubos-slot-a "${loop}p2"
mkfs.xfs -q -L ubos-slot-b "${loop}p3"
mkfs.xfs -q -L ubos-svc "${loop}p4"

root=$work/root
mkdir -p "$root"
mount "${loop}p2" "$root"
mkdir -p "$root"/{proc,sys,dev/pts,boot/efi}
mount "${loop}p1" "$root/boot/efi"

# Pakete ohne Skripte installieren. --nodeps nur, weil packages-omit.txt einzelne
# Abhaengigkeiten bewusst auslaesst; die Pruefung holt der Schritt danach nach.
# Kein "rpm --initdb": das wechselt auf SELinux-Hosts in rpmdb_t und darf hier
# nicht schreiben. "rpm -i" legt die Datenbank selbst an, nur nicht deren Elternpfad.
mkdir -p "$root/usr/lib/sysimage/rpm"
# Ersatz fuer das uebersprungene %pretrans von "filesystem" (usr-merge): sonst legt
# ein frueher entpacktes Paket /lib64 als Verzeichnis an und der Satz bricht ab.
mkdir -p "$root"/usr/{bin,sbin,lib,lib64}
for d in bin sbin lib lib64; do ln -s "usr/$d" "$root/$d"; done
# Alle Sprachen: Das Rocky-Containerimage schraenkt sie sonst auf en_US ein, und
# das Ergebnis hinge davon ab, wo gebaut wird.
rpm --root "$root" --define '_install_langs all' -i --nodeps --noscripts --notriggers "$rpms"/*.rpm
# Offen sein duerfen genau die Anforderungen aus packages-omit.txt. rpm endet dabei
# mit einem Fehler; bleibt seine Ausgabe leer, schlaegt der Vergleich fehl.
{ LC_ALL=C rpm --root "$root" -Va --nofiles --nodigest --nosignature --noscripts || true; } \
  | python3 -I "$repo/scripts/rocky_omit.py" "$repo/deploy/appliance/packages-omit.txt"

# Produktnutzlast vor systemd-sysusers einbauen, damit der Dienstbenutzer entsteht.
# Programme nach /usr/libexec/urbackupos (dort erwarten Server und Agentenvorlage
# Launcher und Engine), Manifest zur spaeteren Identifikation nach /usr/share.
if [ -n "${UBOS_IMAGE_PAYLOAD:-}" ]; then
  install -d -m 0755 "$root/usr/libexec/urbackupos" "$root/usr/share/urbackupos"
  python3 -I -c 'import json, sys; print("\n".join(e["name"] for e in json.load(open(sys.argv[1]))["files"]))' \
    "$UBOS_IMAGE_PAYLOAD/payload.json" | while read -r name; do
    install -m 0755 "$UBOS_IMAGE_PAYLOAD/$name" "$root/usr/libexec/urbackupos/$name"
  done
  install -m 0644 "$UBOS_IMAGE_PAYLOAD/payload.json" "$root/usr/share/urbackupos/payload.json"
  install -m 0644 "$repo/deploy/appliance/release.json" "$root/usr/share/urbackupos/release.json"
  # Vertrauenswurzel fuer Updates. Fehlt sie im Repository, nimmt das System kein
  # Update an. Testschluessel kommen nie ueber dieses Skript in ein Image.
  if [ -f "$repo/deploy/updates/appliance-root.json" ]; then
    install -m 0644 "$repo/deploy/updates/appliance-root.json" "$root/usr/share/urbackupos/update-root.json"
  fi
  install -m 0644 "$repo/deploy/appliance/sysusers.d/urbackupos.conf" "$root/usr/lib/sysusers.d/urbackupos.conf"
  install -m 0644 "$repo/deploy/appliance/tmpfiles.d/urbackupos.conf" "$root/usr/lib/tmpfiles.d/urbackupos.conf"
  for unit in "$repo"/deploy/appliance/systemd/urbackupos-* "$repo"/deploy/appliance/systemd/rustfs.service; do
    install -m 0644 "$unit" "$root/usr/lib/systemd/system/$(basename "$unit")"
  done
fi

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
/srv/ubos/journal /var/log/journal none bind,nofail 0 0
FSTAB
mkdir -p "$root/srv/ubos" "$root/var/log/journal" "$root/etc/systemd/journald.conf.d"
# Systemprotokoll: bleibt ueber Neustart und Slotwechsel, mit fester Obergrenze.
printf '[Journal]\nStorage=persistent\nSystemMaxUse=200M\nSystemKeepFree=1G\nMaxRetentionSec=90day\n' \
  > "$root/etc/systemd/journald.conf.d/00-ubos.conf"
echo ubos-appliance > "$root/etc/hostname"
echo 'LANG=C.UTF-8' > "$root/etc/locale.conf"
# Zeitserver stehen nicht in chrony.conf, sondern in einer eigenen Quelldatei, die
# urbackupos-host bei jedem Start aus der Einstellung der Konsole schreibt.
sed -i '/^pool /d' "$root/etc/chrony.conf"
echo 'sourcedir /etc/chrony.d' >> "$root/etc/chrony.conf"
mkdir -p "$root/etc/chrony.d"
echo 'pool 2.rocky.pool.ntp.org iburst' > "$root/etc/chrony.d/ubos.sources"

# Skripte, die wir mit --noscripts uebersprungen haben, nur soweit noetig nachziehen.
# Diese Kennung gilt nur fuer den Bau; am Ende ist die Datei wieder leer.
chroot "$root" systemd-machine-id-setup
chroot "$root" systemd-sysusers
# Beim Entpacken fehlten die Benutzer noch; Besitzer, Rechte und Capabilities nachziehen.
chroot "$root" rpm --restore -a
# PAM-Stapel und nsswitch.conf sind %ghost und entstehen erst im Paketskript von
# authselect; ohne sie scheitert jede Anmeldung. Derselbe Aufruf wie dort.
chroot "$root" authselect select local --force --nobackup
# Ohne Paketskripte ist keine Unit aktiviert (u. a. fehlt dbus.service): Presets anwenden.
chroot "$root" systemctl preset-all
chroot "$root" systemd-tmpfiles --create || true
chroot "$root" depmod "$kver"
# Feste Namen: grub.cfg liegt einmal auf der EFI-Partition und gilt fuer beide Slots.
# Jeder Slot bringt so seinen eigenen Kernel mit (Updates, #33).
# Die Paketskripte laufen nicht: Ohne diesen Schritt fehlt der Vertrauensspeicher,
# und keine ausgehende TLS-Verbindung (Mail, Webhook, ACME) kommt zustande.
chroot "$root" update-ca-trust extract
[ -s "$root/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem" ] || { echo "Vertrauensspeicher fehlt" >&2; exit 1; }
chroot "$root" dracut --force --no-hostonly --add-drivers "xfs vfat virtio_blk virtio_pci nvme" \
  "/boot/initramfs.img" "$kver"
cp "$root/usr/lib/modules/$kver/vmlinuz" "$root/boot/vmlinuz"

# UEFI-Pfad: shim als Fallback-Loader, grub-Konfiguration daneben.
esp=$root/boot/efi/EFI/BOOT
mkdir -p "$esp"
cp "$root"/boot/efi/EFI/rocky/shimx64.efi "$esp/BOOTX64.EFI"
cp "$root"/boot/efi/EFI/rocky/grubx64.efi "$esp/grubx64.efi"
cp "$root"/boot/efi/EFI/rocky/mmx64.efi "$esp/mmx64.efi" 2>/dev/null || true
# Dieselben Dateien im Slot: Die EFI-Partition steckt in keinem Update. Von hier
# erneuert urbackupos-sysupdate sie auf installierten Geraeten.
install -d -m 0755 "$root/usr/lib/urbackupos/efi"
install -m 0644 "$root"/boot/efi/EFI/rocky/{shimx64,grubx64}.efi "$root/usr/lib/urbackupos/efi/"
# Slot B ist beim Bau leer; sein Dateisystem bekommt es vom Aktualisierungshelfer.
uuid_b=$(blkid -s UUID -o value "${loop}p3")
cat > "$esp/grub.cfg" <<GRUB
# Zwei Slots. ubos_default = normaler Start, ubos_next = Einmalstart. GRUB verbraucht
# ubos_next selbst und bootet ihn nur, wenn save_env gelungen ist; sonst droht auf einem
# kranken Slot eine Schleife.
set timeout=2
# Mit superusers fragt GRUB vor dem Aendern der Startzeile und vor seiner
# Befehlszeile nach einem Kennwort. Es gibt keines, also geht beides nicht. Die
# Slots starten durch --unrestricted ohne Frage.
set superusers="gesperrt"
export superusers
set ubos_default=A
set ubos_next=
search --no-floppy --fs-uuid --set=ubos_esp $uuid_esp
set ubos_envfile=(\$ubos_esp)/EFI/rocky/grubenv
load_env -f \$ubos_envfile ubos_default ubos_next
if [ "\$ubos_default" != "B" ]; then
  set ubos_default=A
fi
set ubos_choice=\$ubos_default
if [ -n "\$ubos_next" ]; then
  set ubos_try=\$ubos_next
  set ubos_next=
  if save_env -f \$ubos_envfile ubos_next; then
    # Nur A oder B gelten; alles andere bleibt beim Standard.
    if [ "\$ubos_try" = "A" -o "\$ubos_try" = "B" ]; then
      set ubos_choice=\$ubos_try
    fi
  fi
fi
# Startet der gewaehlte Eintrag nicht (z. B. leerer oder kaputter Slot), faellt GRUB
# auf den Standard-Slot zurueck.
set fallback=slot\$ubos_default
set default=slot\$ubos_choice
menuentry --unrestricted --id slotA 'UrBackupOS slot A' {
  search --no-floppy --fs-uuid --set=root $uuid_a
  linux /boot/vmlinuz root=UUID=$uuid_a ro ubos.slot=A console=tty0 console=ttyS0,115200 rd.shell=0 rd.emergency=reboot panic=10 selinux=1 enforcing=1 systemd.ssh_auto=no
  initrd /boot/initramfs.img
}
menuentry --unrestricted --id slotB 'UrBackupOS slot B' {
  search --no-floppy --fs-uuid --set=root $uuid_b
  linux /boot/vmlinuz root=UUID=$uuid_b ro ubos.slot=B console=tty0 console=ttyS0,115200 rd.shell=0 rd.emergency=reboot panic=10 selinux=1 enforcing=1 systemd.ssh_auto=no
  initrd /boot/initramfs.img
}
GRUB

# Die Umgebungsdatei muss existieren (der Adapter verlangt es); Standard ist Slot A.
chroot "$root" /usr/bin/grub2-editenv /boot/efi/EFI/rocky/grubenv create
chroot "$root" /usr/bin/grub2-editenv /boot/efi/EFI/rocky/grubenv set ubos_default=A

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
ExecStart=/bin/sh -c 'echo "UBOS-IMAGE-BOOT-OK \$\$(grep -o ubos.slot=[AB] /proc/cmdline) services=\$\$(findmnt -no SOURCE /srv/ubos)" > /dev/ttyS0'
[Install]
WantedBy=multi-user.target
UNIT
chroot "$root" systemctl enable ubos-boot-marker.service
chroot "$root" systemctl set-default multi-user.target
# Haertung. Root ist gesperrt (kein Passwort, kein Konsolenlogin). SSH bleibt aus,
# ausser fuer das Labor ist ein oeffentlicher Schluessel angegeben:
#   sudo UBOS_IMAGE_SSH_KEY=/pfad/zu/key.pub build-image.sh ...
# Die SSH-Sockets des systemd-ssh-generator (AF_UNIX, vsock) schaltet die
# Kernelzeile mit systemd.ssh_auto=no ab.
sed -i 's/^root:[^:]*:/root:!*:/' "$root/etc/shadow"
ssh_rule=""
if [ -n "${UBOS_IMAGE_SSH_KEY:-}" ]; then
  install -d -m 0700 "$root/root/.ssh"
  install -m 0600 "$UBOS_IMAGE_SSH_KEY" "$root/root/.ssh/authorized_keys"
  mkdir -p "$root/etc/ssh/sshd_config.d"
  printf 'PermitRootLogin prohibit-password\nPasswordAuthentication no\nKbdInteractiveAuthentication no\nPermitEmptyPasswords no\n' \
    > "$root/etc/ssh/sshd_config.d/00-ubos.conf"
  chroot "$root" systemctl enable sshd.service
  ssh_rule="tcp dport 22 accept"
else
  chroot "$root" systemctl disable sshd.service || true
fi

# Agenten/API (9300, mTLS) und Weboberflaeche (9301) stehen in der Kette ubos_access.
# Sie ist im Grundregelwerk leer; urbackupos-firewall fuellt sie beim Start aus der
# gespeicherten Einstellung der Konsole, ohne Einstellung mit "alle Netze".

# Firewall: alles Eingehende verboten, ausser Loopback, Antworten und (nur mit Labor-Schluessel) SSH.
cat > "$root/etc/sysconfig/nftables.conf" <<NFT
flush ruleset
table inet ubos_filter {
  chain input {
    type filter hook input priority 0; policy drop;
    iif lo accept
    ct state established,related accept
    ct state invalid drop
    ip protocol icmp icmp type echo-request limit rate 5/second accept
    icmpv6 type { nd-neighbor-solicit, nd-neighbor-advert, nd-router-advert, echo-request } accept
    udp dport 546 accept
    ip daddr 224.0.0.251 udp dport 5353 accept
    $ssh_rule
    jump ubos_access
  }
  chain ubos_access {
  }
  chain forward {
    type filter hook forward priority 0; policy drop;
  }
}
NFT
chroot "$root" systemctl enable nftables.service


# Zweite Bootmarke: belegt, dass die Haertung im gestarteten System wirkt.
cat > "$root/etc/systemd/system/ubos-hardening-marker.service" <<UNIT
[Unit]
Description=UrBackupOS Haertungsmarke
After=multi-user.target nftables.service
Wants=nftables.service
RequiresMountsFor=/srv/ubos
[Service]
Type=oneshot
ExecStart=/bin/sh -c 'echo "UBOS-IMAGE-HARDENING selinux=\$\$(getenforce) rootpw=\$\$(passwd -S root | cut -d" " -f2) nft_input_drop=\$\$(nft list chain inet ubos_filter input | grep -c "policy drop") sshd=\$\$(systemctl is-active sshd.service) sshsockets=\$\$(systemctl list-units --type=socket --state=active --no-legend "sshd*" | wc -l) svclabel=\$\$(stat -c %%C /srv/ubos | cut -d: -f3)" > /dev/ttyS0'
[Install]
WantedBy=multi-user.target
UNIT
chroot "$root" systemctl enable ubos-hardening-marker.service

# Produkt: Server-Unit aktivieren (startet erst mit eingerichteter Konfiguration).
# Datenpool: Pool-Pfad-Unit an (die Konsole legt den Pool an, Bestaetigung per
# Phrase und Plan-Digest), RustFS an (startet erst, wenn alle acht Slots
# eingehaengt sind). Die Pfad-Units fuer Quellen und Quota starten nur auf eine
# Anfrage des Servers, ebenso Firewall, Name und Zeit, Neustart.
# Netzwerk: gespeicherte Adresse vor NetworkManager bereitlegen, Aenderungen der
# Konsole nur auf Anfrage und mit Probezeit.
# Dritte Bootmarke: Programme laufen als Dienstbenutzer unter SELinux, Units geladen.
if [ -n "${UBOS_IMAGE_PAYLOAD:-}" ]; then
  chroot "$root" systemctl enable urbackupos-directories.service urbackupos-setup.service urbackupos-server.service urbackupos-network-restore.service urbackupos-network.path urbackupos-firewall-restore.service urbackupos-firewall.path urbackupos-host-restore.service urbackupos-host.path urbackupos-mdns.service urbackupos-power.path urbackupos-config.path urbackupos-config-copy.path urbackupos-config-restore.path urbackupos-config-settle.service urbackupos-disks.timer urbackupos-sysupdate.path urbackupos-sysupdate-boot.service urbackupos-sysupdate-settle.service urbackupos-sysupdate-loader.service urbackupos-journal.socket urbackupos-pool.path urbackupos-pool-source.path urbackupos-quota.path urbackupos-pool-open.service rustfs.service
  # Platten fragt nur der eigene Leser. smartd kaeme sonst beim ersten Start ueber
  # die Voreinstellung von Rocky dazu.
  chroot "$root" systemctl mask smartd.service
  # Notfallmenue statt Anmeldung auf Bildschirm und serieller Konsole. Niemand kann
  # sich dort anmelden; logind oeffnet auch auf den anderen Konsolen keine Anmeldung.
  chroot "$root" systemctl enable urbackupos-console@tty1.service urbackupos-console@ttyS0.service
  chroot "$root" systemctl mask getty@tty1.service serial-getty@ttyS0.service autovt@.service
  mkdir -p "$root/etc/systemd/logind.conf.d"
  printf '[Login]\nNAutoVTs=0\nReserveVT=0\n' > "$root/etc/systemd/logind.conf.d/00-ubos.conf"
  cat > "$root/etc/systemd/system/ubos-payload-marker.service" <<'UNIT'
[Unit]
Description=UrBackupOS Nutzlastmarke
After=multi-user.target systemd-tmpfiles-setup.service urbackupos-setup.service urbackupos-server.service
RequiresMountsFor=/srv/ubos
[Service]
Type=oneshot
User=urbackupos
ExecStartPre=/bin/sleep 5
Group=urbackupos
StandardOutput=file:/dev/ttyS0
ExecStart=/bin/sh -c 'echo "UBOS-IMAGE-PAYLOAD user=$$(id -un) ctx=$$(id -Z | cut -d: -f3) files=$$(ls /usr/libexec/urbackupos | wc -l) server=$$(/usr/libexec/urbackupos/urbackupos-server --version) statedir=$$(stat -c %%U:%%a:%%m /srv/ubos/server 2>/dev/null || echo fehlt) server_unit=$$(systemctl is-enabled urbackupos-server.service)/$$(systemctl show -P ConditionResult urbackupos-server.service) paths=$$(systemctl is-enabled urbackupos-firewall.path urbackupos-pool.path urbackupos-pool-source.path urbackupos-quota.path | paste -sd, -) firewall=$$(systemctl show -P Result urbackupos-firewall-restore.service) setup=$$(systemctl show -P Result urbackupos-setup.service) config=$$(test -f /srv/ubos/server/server.json && echo ja || echo nein) server_state=$$(systemctl is-active urbackupos-server.service) rustfs=$$(systemctl is-enabled rustfs.service)/$$(systemctl show -P ConditionResult rustfs.service) pool_open=$$(systemctl show -P Result urbackupos-pool-open.service)/$$(systemctl show -P ConditionResult urbackupos-pool-open.service) crypttab_bytes=$$(stat -c %%s /etc/crypttab 2>/dev/null || echo fehlt) engine=$$(test -x /usr/libexec/urbackupos/rustfs && echo ja || echo nein)"'
[Install]
WantedBy=multi-user.target
UNIT
  chroot "$root" systemctl enable ubos-payload-marker.service
fi

# SELinux: Policy ist im Satz, Modus erzwingend; alle Dateien nach der Policy etikettieren
# (ESP ist vfat ohne xattr und bleibt aussen vor). Das Dienste-Dateisystem muss
# dafuer eingehaengt und eigens genannt sein (setfiles steigt von "/" nicht in
# andere Dateisysteme ab), sonst bleibt es unlabeled_t.
mount "${loop}p4" "$root/srv/ubos"
# Das Zustandsverzeichnis muss auf dem Dienste-Dateisystem selbst liegen. Zur
# Bootzeit laeuft systemd-tmpfiles-setup schon vor dem Einhaengen (nofail-Mounts
# haelt local-fs.target nicht auf) und legte es sonst nur unter dem Mountpunkt an.
if [ -n "${UBOS_IMAGE_PAYLOAD:-}" ]; then
  chroot "$root" systemd-tmpfiles --create /usr/lib/tmpfiles.d/urbackupos.conf
fi
printf 'SELINUX=enforcing\nSELINUXTYPE=targeted\n' > "$root/etc/selinux/config"
# Das Journal liegt im Dienstebereich, braucht aber die Marke von /var/log/journal.
echo '/srv/ubos/journal(/.*)? system_u:object_r:var_log_t:s0' \
  >> "$root/etc/selinux/targeted/contexts/files/file_contexts.local"
chroot "$root" setfiles -F -e /proc -e /sys -e /dev -e /boot/efi \
  /etc/selinux/targeted/contexts/files/file_contexts / /srv/ubos
# Die Verzeichnisse unter den Einhaengepunkten sieht setfiles so nicht, und fuer
# manches kennt die Policy keine Marke. Auf einem Rechner ohne SELinux bliebe
# beides ohne; dann passt ein installiertes Update nicht zu seinem Manifest.
mkdir "$work/bare"; mount --bind "$root" "$work/bare"
chroot "$work/bare" setfiles -F /etc/selinux/targeted/contexts/files/file_contexts /dev /proc /sys /boot/efi /srv/ubos
python3 -I - "$work/bare" <<'LABEL'
import os, sys
name = "security.selinux"
def label(path):
    try:
        have = os.getxattr(path, name, follow_symlinks=False)
    except OSError:
        return b""
    return b"" if b":unlabeled_t:" in have else have
top = os.lstat(sys.argv[1]).st_dev
if not label(sys.argv[1]):
    sys.exit("Die Wurzel hat keine SELinux-Marke")
for parent, dirs, files in os.walk(sys.argv[1]):
    want = label(parent)
    for entry in dirs + files:
        path = os.path.join(parent, entry)
        if os.lstat(path).st_dev == top and not label(path):
            os.setxattr(path, name, want, follow_symlinks=False)
LABEL
umount "$work/bare"

# Jedes Geraet braucht seine eigene Kennung. Leer erzeugt systemd sie beim ersten
# Start und schreibt sie fest; Updates nehmen sie in den anderen Slot mit. Nicht
# "uninitialized": Das wendete beim ersten Start alle Presets neu an.
build_id=$(cat "$root/etc/machine-id")
[ "${#build_id}" = 32 ] || { echo "Baukennung fehlt" >&2; exit 1; }
: > "$root/etc/machine-id"
if grep -rlF --exclude-dir=proc --exclude-dir=sys --exclude-dir=dev -e "$build_id" "$root"; then
  echo "Baukennung steht noch in diesen Dateien" >&2; exit 1
fi

sync
# Slot-Archiv fuer das Updatepaket: derselbe Slot, nur lesend und ohne die uebrigen
# Dateisysteme eingehaengt. Das Unterschreiben geschieht woanders (urbackupos-sysrelease sign).
if [ -n "${UBOS_IMAGE_SLOT_OUT:-}" ]; then
  : "${UBOS_IMAGE_SLOT_TOOL:?urbackupos-sysrelease fehlt}"
  for m in dev/pts dev sys proc boot/efi srv/ubos ""; do umount "$root/$m"; done
  mount -o ro "${loop}p2" "$root"
  "$UBOS_IMAGE_SLOT_TOOL" pack --slot "$root" --out "$UBOS_IMAGE_SLOT_OUT"
fi
echo "Image fertig: $image (kernel $kver)"
