#!/usr/bin/env bash
# Unterschreibt ein Slot-Archiv mit dem Freigabeschluessel aus der Umgebung.
#   sign-release.sh [--dev] <urbackupos-sysrelease> <slot-verzeichnis> <paket.ubos>
# Beide Kanaele haben denselben Schluessel. Mit --dev unterschreibt das Werkzeug nur
# Dev-Staende, ohne --dev nur stabile Versionen.
# Schluessel und Passwort stehen nur in einem privaten Verzeichnis im
# Arbeitsspeicher, nie auf einer Befehlszeile und nie in der Ausgabe.
set -euo pipefail
set +x
umask 077
dev=()
if [ "${1:-}" = --dev ]; then dev=(--dev); shift; fi
tool=${1:?werkzeug}; slot=${2:?slot-verzeichnis}; out=${3:?paket}
[ -n "${UBOS_RELEASE_KEY:-}" ] && [ -n "${UBOS_RELEASE_KEY_PASSWORD:-}" ] || { echo "Secrets UBOS_RELEASE_KEY und UBOS_RELEASE_KEY_PASSWORD fehlen" >&2; exit 1; }
keys=$(mktemp -d /dev/shm/ubos-sign.XXXXXX)
trap 'rm -rf "$keys"' EXIT
printf '%s' "$UBOS_RELEASE_KEY" | base64 -d > "$keys/release-key.age" 2>/dev/null || { echo "UBOS_RELEASE_KEY ist kein Base64" >&2; exit 1; }
printf '%s\n' "$UBOS_RELEASE_KEY_PASSWORD" > "$keys/pass"
unset UBOS_RELEASE_KEY UBOS_RELEASE_KEY_PASSWORD
cp -- "$(dirname -- "$0")/../../deploy/updates/roots.json" "$keys/roots.json"
"$tool" sign "${dev[@]}" --keys "$keys" --release "$slot" --out "$out" --passphrase-file "$keys/pass"
