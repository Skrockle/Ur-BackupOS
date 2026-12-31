#!/usr/bin/env bash
# Unterschreibt ein Slot-Archiv mit dem Freigabeschluessel aus der Umgebung.
#   sign-release.sh [--dev] <urbackupos-sysrelease> <slot-verzeichnis> <paket.ubos>
# Mit --dev gilt der eigene Schluessel der Dev-Staende (UBOS_DEV_KEY,
# UBOS_DEV_KEY_PASSWORD) mit eigener Kette; er kann keine stabile Version
# unterschreiben und der andere keinen Dev-Stand.
# Schluessel und Passwort stehen nur in einem privaten Verzeichnis im
# Arbeitsspeicher, nie auf einer Befehlszeile und nie in der Ausgabe.
set -euo pipefail
set +x
umask 077
key=UBOS_RELEASE_KEY; roots=roots.json; dev=()
if [ "${1:-}" = --dev ]; then key=UBOS_DEV_KEY; roots="roots-dev.json"; dev=(--dev); shift; fi
password=${key}_PASSWORD
tool=${1:?werkzeug}; slot=${2:?slot-verzeichnis}; out=${3:?paket}
[ -n "${!key:-}" ] && [ -n "${!password:-}" ] || { echo "Secrets $key und $password fehlen" >&2; exit 1; }
keys=$(mktemp -d /dev/shm/ubos-sign.XXXXXX)
trap 'rm -rf "$keys"' EXIT
printf '%s' "${!key}" | base64 -d > "$keys/release-key.age" 2>/dev/null || { echo "$key ist kein Base64" >&2; exit 1; }
printf '%s\n' "${!password}" > "$keys/pass"
unset "$key" "$password"
cp -- "$(dirname -- "$0")/../../deploy/updates/$roots" "$keys/roots.json"
"$tool" sign "${dev[@]}" --keys "$keys" --release "$slot" --out "$out" --passphrase-file "$keys/pass"
