#!/usr/bin/env bash
# Haelt die Bauteile fuer Dev-Staende auf dem Runner vor.
#   dev-inputs.sh <ablage> <name des release> <https-adresse des release>
# Gibt das Verzeichnis aus. Sein Name haengt an der Lockdatei im Checkout: Ein
# neuer Paketsatz wird neu geholt, der alte verschwindet vorher. Es laeuft immer
# nur ein Bau (concurrency in appliance-dev.yml).
set -euo pipefail
store=${1:?ablage}; inputs=${2?name}; source=${3:?adresse}
here=$(cd "$(dirname -- "$0")" && pwd)
case "$inputs" in ''|*[!A-Za-z0-9._-]*|.*) echo 'UBOS_BUILD_INPUTS nennt kein Release' >&2; exit 1;; esac
shopt -s nullglob
locks=("$here"/../../deploy/appliance/bundle-lock-*.json)
[ ${#locks[@]} -gt 0 ] || { echo 'keine Lockdatei deploy/appliance/bundle-lock-*.json; wurde sie umbenannt?' >&2; exit 1; }
for lock in "${locks[@]}"; do
  [ -s "$lock" ] || { echo "leere Lockdatei: $lock" >&2; exit 1; }
done
digest=$(cat -- "${locks[@]}" | sha256sum | cut -c1-16)
kept="$store/inputs-$inputs-$digest"
for old in "$store"/inputs-*; do
  [ "$old" = "$kept" ] || rm -rf --one-file-system -- "$old"
done
if [ ! -d "$kept" ]; then
  bash "$here/fetch-inputs.sh" "$source" "$kept.part" >&2
  mv -T -- "$kept.part" "$kept"
fi
echo "$kept"
