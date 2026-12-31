#!/usr/bin/env bash
# Baut das Image aus dem Commit im Checkout und startet es zweimal in einer VM.
#   candidate-test.sh <https-adresse der bauteile> <neues arbeitsverzeichnis>
# Holt die Pakete auf demselben Weg wie ein Freigabebau (fetch-inputs.sh), prueft
# also auch, ob alles dort liegt. Schreibt summary.md; sie nennt bei einem Fehler
# den Schritt. Unterschreibt und veroeffentlicht nichts.
set -euo pipefail
source=${1:?adresse}; work=${2:?arbeitsverzeichnis}
repo=$(cd "$(dirname -- "$0")/../.." && pwd); cd "$repo"
mkdir "$work"; work=$(realpath -e "$work"); mkdir "$work/image" "$work/slot"
step=Vorbereitung
finish() {
  code=$?
  [ $code = 0 ] || printf '**Fehlgeschlagen bei: %s**\n\nNäheres steht im Protokoll des Laufs.\n' "$step" >> "$work/summary.md"
  # Was der Container als root angelegt hat, darf auf dem Runner nur er loeschen.
  image=$(sed -n 's/^image=\(docker\.io[^ ]*\).*/\1/p' scripts/image/container-build.sh)
  docker run --rm --network none -v "$work/image:/clean" "$image" find /clean -mindepth 1 -delete || true
  rm -rf --one-file-system "$work/inputs" "$work/payload" "$work/slot" "$work/image"
}
trap finish EXIT
: > "$work/summary.md"
step="Bauteile holen"
bash scripts/image/fetch-inputs.sh "$source" "$work/inputs"
step="Programme bauen"
CGO_ENABLED=0 go build -trimpath -o "$work/sysrelease" ./cmd/urbackupos-sysrelease
python3 -I scripts/appliance_payload.py build --repo "$repo" --out "$work/payload" --restic "$work/inputs/restic" --rustfs "$work/inputs/rustfs"
step="Image bauen"
UBOS_CONTAINER_TOOL="$repo/scripts/image/keep-image.sh" UBOS_KEEP_IMAGE="$work/image" \
  bash scripts/image/container-build.sh "$work/inputs" "$work/payload" "$work/sysrelease" "$work/slot/full"
echo "- Image gebaut, Slot-Archiv $(($(stat -c %s "$work/slot/full/slot.tar.gz") / 1000000)) MB" >> "$work/summary.md"
rm -rf --one-file-system "$work/inputs" "$work/payload"
for mode in std secureboot; do
  step="Start in der VM ($mode)"
  bash scripts/image/boot-test.sh "$work/image/appliance.raw" "$work/boot-$mode" "$mode" || {
    python3 -I -c 'import json, sys; [print("- " + p) for p in json.load(open(sys.argv[1]))["problems"]]' "$work/boot-$mode/result.json" >> "$work/summary.md" || true
    exit 1
  }
  name="ohne Secure Boot"; [ $mode = std ] || name="mit Secure Boot"
  echo "- Start in der VM $name gesund ($(cat "$work/boot-$mode/run"))" >> "$work/summary.md"
done
