#!/usr/bin/env bash
# Holt die festgelegten Bauteile, die es sonst nirgends dauerhaft gibt.
#   fetch-inputs.sh <https-adresse des release> <neues verzeichnis>
# Ergebnis: rpms/, tools/, restic, rustfs. rpms/ enthaelt genau den Satz aus der
# Lockdatei im Checkout: Was davon im Archiv liegt, kommt von dort, der Rest einzeln
# aus dem Release "rocky-packages" (Dateiname <sha256>.rpm, siehe
# scripts/rocky_packages_publish.py). Das Archiv muss sich deshalb nicht mit jedem
# Rocky-Update aendern.
# Verbindlich pruefen appliance_payload.py und build-image.sh Groesse und SHA-256
# gegen die Angaben im Checkout, bevor sie etwas verwenden. Fuer tools/ (nur
# Werkzeug des Baus) verlangt container-build.sh die Rocky-Signatur.
set -euo pipefail
source=${1:?adresse}; out=${2:?verzeichnis}
case "$source" in https://*/releases/download/?*) ;; *) echo "Die Variable UBOS_BUILD_INPUTS nennt kein Release" >&2; exit 1;; esac
here=$(cd "$(dirname -- "$0")" && pwd)
shopt -s nullglob
locks=("$here"/../../deploy/appliance/bundle-lock-*.json)
[ ${#locks[@]} = 1 ] || { echo "genau eine Lockdatei erwartet, gefunden: ${#locks[@]}" >&2; exit 1; }
mkdir "$out"; mkdir "$out/rpms"
get() { curl -fsS --proto =https --max-redirs 0 --retry 3 --max-time 1200 "$@"; }
get "$source/inputs.txt" > "$out/inputs.txt"
# tar -B: An den Grenzen der Teile liefert die Pipe weniger als einen Block.
while read -r name; do
  case "$name" in inputs.tar.[0-9][0-9]) ;; *) echo "unbekannter Teil: $name" >&2; exit 1;; esac
  get "$source/$name"
done < "$out/inputs.txt" | tar -xB --no-same-owner --no-same-permissions -C "$out" rpms tools restic rustfs
chmod 0755 "$out/restic" "$out/rustfs"
packages=${source%/releases/download/*}/releases/download/rocky-packages
python3 -I "$here/../rocky_packages_select.py" "${locks[0]}" "$out/rpms" > "$out/missing.txt"
while read -r digest name; do
  echo "aus rocky-packages: $name"
  get -o "$out/rpms/$name" "$packages/$digest.rpm"
done < "$out/missing.txt"
