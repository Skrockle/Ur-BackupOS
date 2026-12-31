#!/usr/bin/env bash
# Startet ein gebautes Image in einer VM und prueft, ob es gesund hochkommt.
#   boot-test.sh <image.raw> <neues ergebnisverzeichnis> [std|secureboot]
# Geprueft wird: Bootmarken, SELinux erzwingend, Firewall, Server aktiv, keine
# fehlgeschlagene Unit, keine unbekannte SELinux-Ablehnung, und die Weboberflaeche
# liefert auf 9301 die Ersteinrichtung. Das Image bleibt unveraendert (snapshot).
#
# qemu und OVMF laufen im selben festgelegten Rocky-Container wie der Bau; dnf
# installiert sie dort nur mit gueltiger Rocky-Signatur. Mit /dev/kvm dauert der
# Start rund eine Minute, ohne rechnet qemu selbst (UBOS_BOOT_TCG=1 erzwingt das).
# Der Container hat Netz, bekommt aber weder Geheimnisse noch das Quellverzeichnis.
set -euo pipefail

if [ "${1:-}" = --inside ]; then
  mode=$2; limit=$3; out=/out
  trap 'chown -R --reference=/out /out' EXIT
  dnf -q -y --setopt=install_weak_deps=False --setopt=gpgcheck=1 install qemu-kvm-core edk2-ovmf > "$out/dnf.log" 2>&1 \
    || { tail -5 "$out/dnf.log" >&2; echo "qemu nicht installierbar" >&2; exit 1; }
  ovmf=/usr/share/edk2/ovmf
  if [ "$mode" = secureboot ]; then
    machine=q35,smm=on; code=$ovmf/OVMF_CODE.secboot.fd; vars=$ovmf/OVMF_VARS.secboot.fd
    extra=(-global driver=cfi.pflash01,property=secure,value=on)
  else
    machine=q35; code=$ovmf/OVMF_CODE.fd; vars=$ovmf/OVMF_VARS.fd; extra=()
  fi
  cp "$vars" /vars.fd
  if [ -c /dev/kvm ]; then cpu=(-accel kvm -cpu host); else cpu=(-accel tcg,thread=multi -cpu max); fi
  log=$out/serial.log; : > "$log"
  TMPDIR=/out timeout $((limit + 120)) /usr/libexec/qemu-kvm -machine "$machine" "${cpu[@]}" -smp 2 -m 1536 -display none "${extra[@]}" \
    -drive "if=pflash,format=raw,readonly=on,file=$code" -drive if=pflash,format=raw,file=/vars.fd \
    -serial "file:$log" -drive file=/image.raw,format=raw,if=virtio,snapshot=on \
    -netdev user,id=n,restrict=on,hostfwd=tcp:127.0.0.1:9301-:9301 -device virtio-net-pci,netdev=n > "$out/qemu.log" 2>&1 &
  vm=$!
  while [ $SECONDS -lt "$limit" ] && kill -0 $vm 2>/dev/null && ! grep -aq 'UBOS-IMAGE-PAYLOAD user=' "$log"; do sleep 1; done
  echo "accel=${cpu[1]} mode=$mode seconds=$SECONDS" > "$out/run"
  # Vor dem Zugang angelegt gibt es nur die Ersteinrichtung. Der Server nimmt nur
  # Anfragen an seine eigene Adresse an; 10.0.2.15 gibt ihm das Netz von qemu.
  curl -ks --retry 10 --retry-all-errors --retry-delay 2 --max-time 60 -o "$out/setup.html" -w '%{http_code}\n' \
    --connect-to ::127.0.0.1:9301 https://10.0.2.15:9301/admin/setup > "$out/http" || true
  sleep 5
  kill $vm 2>/dev/null || true; wait $vm 2>/dev/null || true
  exit
fi

here=$(cd "$(dirname -- "$0")" && pwd)
raw=$(realpath -e "${1:?image.raw}"); out=${2:?ergebnisverzeichnis}; mode=${3:-std}
case "$mode" in std|secureboot) ;; *) echo "std oder secureboot erwartet" >&2; exit 1;; esac
mkdir "$out"; out=$(realpath -e "$out")
image=$(sed -n 's/^image=\(docker\.io\/rockylinux\/rockylinux@sha256:[0-9a-f]\{64\}\)\( .*\)\?$/\1/p' "$here/container-build.sh")
[ -n "$image" ] || { echo "Containerimage nicht gefunden" >&2; exit 1; }
kvm=(); limit=${UBOS_BOOT_SECONDS:-300}
if [ -c /dev/kvm ] && [ -z "${UBOS_BOOT_TCG:-}" ]; then kvm=(--device /dev/kvm); else limit=${UBOS_BOOT_SECONDS:-1500}; fi
docker=${UBOS_CONTAINER_TOOL:-docker}; name=ubos-boot-test-$$
trap '"$docker" rm -f "$name" >/dev/null 2>&1 || true' EXIT
trap 'exit 1' INT TERM
"$docker" run --rm --init --name "$name" "${kvm[@]}" -v "$raw:/image.raw:ro" -v "$out:/out" \
  -v "$here/boot-test.sh:/boot-test.sh:ro" "$image" bash /boot-test.sh --inside "$mode" "$limit"
python3 -I "$here/boot_check.py" "$out" "$mode"
