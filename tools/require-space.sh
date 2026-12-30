#!/usr/bin/env bash
# Bricht vor einem grossen Bau ab, wenn der Platz nicht reicht.
#   require-space.sh <GiB> <verzeichnis>...
set -euo pipefail
need=${1:?GiB}; shift
for dir in "$@"; do
  free=$(df -Pk -- "$dir" | awk 'NR == 2 {print $4}')
  case "$free" in ''|*[!0-9]*) echo "::error::Freier Platz unbekannt: $dir"; exit 1;; esac
  if [ "$free" -lt $((need * 1024 * 1024)) ]; then
    echo "::error::Zu wenig Platz auf dem Runner: $dir hat $((free / 1024 / 1024)) GiB frei, gebraucht werden $need GiB. Es wurde nichts gebaut oder veroeffentlicht."
    exit 1
  fi
  echo "$dir: $((free / 1024 / 1024)) GiB frei"
done
