#!/usr/bin/env bash
# Holt die festgelegten Bauteile, die es sonst nirgends dauerhaft gibt.
#   fetch-inputs.sh <https-adresse des release> <neues verzeichnis>
# Ergebnis: rpms/, tools/, restic, rustfs. Hier wird nichts geprueft ausser der
# Vollstaendigkeit; Groesse und SHA-256 pruefen appliance_payload.py und
# build-image.sh gegen die Angaben im Checkout, bevor sie etwas verwenden. Fuer
# tools/ (nur Werkzeug des Baus) verlangt container-build.sh die Rocky-Signatur.
set -euo pipefail
source=${1:?adresse}; out=${2:?verzeichnis}
case "$source" in https://*/releases/download/?*) ;; *) echo "Die Variable UBOS_BUILD_INPUTS nennt kein Release" >&2; exit 1;; esac
mkdir "$out"; mkdir "$out/rpms"
fetch() { curl -fsS --proto =https --max-redirs 0 --retry 3 --max-time 1200 "$source/$1"; }
fetch inputs.txt > "$out/inputs.txt"
# tar -B: An den Grenzen der Teile liefert die Pipe weniger als einen Block.
while read -r name; do
  case "$name" in inputs.tar.[0-9][0-9]) ;; *) echo "unbekannter Teil: $name" >&2; exit 1;; esac
  fetch "$name"
done < "$out/inputs.txt" | tar -xB --no-same-owner --no-same-permissions -C "$out" rpms tools restic rustfs
chmod 0755 "$out/restic" "$out/rustfs"
