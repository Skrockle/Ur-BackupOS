#!/usr/bin/env bash
# Stellt sich fuer container-build.sh vor Docker (UBOS_CONTAINER_TOOL) und legt
# /var/tmp des Baucontainers in ein eigenes Verzeichnis. So bleibt das ganze Image
# fuer boot-test.sh erhalten; sonst kommt nur das Slot-Archiv heraus.
#   UBOS_KEEP_IMAGE=<absolutes leeres verzeichnis>
set -euo pipefail
: "${UBOS_KEEP_IMAGE:?verzeichnis fehlt}"
if [ "${1:-}" = run ]; then shift; exec docker run -v "$UBOS_KEEP_IMAGE:/var/tmp" "$@"; fi
exec docker "$@"
