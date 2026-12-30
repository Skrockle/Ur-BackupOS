#!/usr/bin/env bash
# Baut Image und Slot-Archiv in einem privilegierten Wegwerf-Container. Damit
# braucht der Runner weder sudo noch rpm, nur Docker.
#   container-build.sh <bauteile> <nutzlast> <urbackupos-sysrelease> <neues slot-verzeichnis> [release.json]
# Der Container hat kein Netz und bekommt keine Umgebung des Aufrufers. Geheimnisse
# gehoeren nie hierher: unterschrieben wird in einem anderen Job (sign-release.sh).
set -euo pipefail
image=docker.io/rockylinux/rockylinux@sha256:d24beedc58f79b9e0e9289fedaa4fcbcbe692b1438883a86f177fd7c51053ca8 # 10.3

if [ "${1:-}" = --inside ]; then
  trap 'chown -R --reference=/out /out' EXIT
  # Werkzeuge, die im Containerimage fehlen, nur mit gueltiger Rocky-Signatur.
  rpm --import /etc/pki/rpm-gpg/RPM-GPG-KEY-Rocky-10
  # Ohne Abhaengigkeitspruefung: device-mapper-libs verlangt formal ganz systemd,
  # gebraucht wird nur die Bibliothek.
  rpm -i --nodeps --define '_pkgverify_level all' /in/tools/{dosfstools,parted}-[0-9]*.rpm \
    /in/rpms/{xfsprogs,inih,libedit,userspace-rcu,device-mapper-libs}-[0-9]*.rpm
  # Das ganze Image bleibt im Container; heraus kommt nur das Slot-Archiv.
  [ ! -f /release.json ] || export UBOS_IMAGE_RELEASE=/release.json
  UBOS_IMAGE_PAYLOAD=/payload UBOS_IMAGE_SLOT_OUT=/out/slot UBOS_IMAGE_SLOT_TOOL=/sysrelease \
    bash /src/scripts/image/build-image.sh /in/rpms /var/tmp/appliance.raw
  exit
fi

inputs=$(realpath -e "${1:?bauteile}"); payload=$(realpath -e "${2:?nutzlast}"); tool=$(realpath -e "${3:?sysrelease}")
out=${4:?slot-verzeichnis}
release=()
[ -z "${5:-}" ] || release=(-v "$(realpath -e "$5"):/release.json:ro")
[ ! -e "$out" ] || { echo "Ziel existiert schon: $out" >&2; exit 1; }
repo=$(cd "$(dirname -- "$0")/../.." && pwd)
docker=${UBOS_CONTAINER_TOOL:-docker}
name=ubos-image-build-$$
box=$(mktemp -d "$(dirname -- "$out")/slot-build.XXXXXX")
trap '"$docker" rm -f "$name" >/dev/null 2>&1 || true; rm -rf --one-file-system "$box"' EXIT
trap 'exit 1' INT TERM
# /dev des Hosts: Der Kernel legt die Partitionsknoten des Loop-Geraets erst
# waehrend des Baus an, im eigenen /dev des Containers erschienen sie nicht.
"$docker" run --rm --init --name "$name" --privileged --network none -v /dev:/dev \
  -v "$repo:/src:ro" -v "$inputs:/in:ro" -v "$payload:/payload:ro" -v "$tool:/sysrelease:ro" -v "$box:/out" "${release[@]}" \
  "$image" bash /src/scripts/image/container-build.sh --inside
mv -T "$box/slot" "$out"
