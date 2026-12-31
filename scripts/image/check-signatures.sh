#!/usr/bin/env bash
# Prueft Rocky-Signatur, Groesse und SHA-256 jedes Pakets eines Verzeichnisses.
#   check-signatures.sh <rpm-verzeichnis> <lockdatei> <schluesseldatei> <urbackupos-check>
# Das Verzeichnis muss genau den Satz der Lockdatei enthalten. rpmkeys laeuft im
# selben festgelegten Rocky-Container wie der Bau, ohne Netz und ohne Rechte am
# Rechner; der Runner hat kein rpm.
set -euo pipefail
here=$(cd "$(dirname -- "$0")" && pwd)
if [ "${1:-}" = --inside ]; then
  mkdir /stage; cp /rpms/*.rpm /stage/; cp /check /stage/urbackupos-check-0
  python3 -I - /lock.json /rocky.json > /request.json <<'PY'
import hashlib, json, os, sys
check = open("/check", "rb").read()
packages = json.load(open(sys.argv[1]))["packages"]
component = {"name": "urbackupos-check", "version": "0", "sha256": hashlib.sha256(check).hexdigest(), "bytes": len(check)}
json.dump({"format": 1, "profile": "usb", "rocky_release": "10", "schema_span": {"min": 1, "max": 1},
           "slot_payload_bytes": 4 << 30, "packages": packages, "components": [component],
           "files_root": "/stage", "key_file": "/key", "key_sha256": json.load(open(sys.argv[2]))["key_sha256"]}, sys.stdout)
PY
  /check appliance-bundle-signatures /request.json > /result.json
  python3 -I -c 'import json; r = json.load(open("/result.json")); assert r["signed_verified"] is True; print("Signaturen gueltig:", r["signatures_verified"])'
  exit
fi
rpms=$(realpath -e "${1:?rpm-verzeichnis}"); lock=$(realpath -e "${2:?lockdatei}")
key=$(realpath -e "${3:?schluesseldatei}"); check=$(realpath -e "${4:?urbackupos-check}")
image=$(sed -n 's/^image=\(docker\.io\/rockylinux\/rockylinux@sha256:[0-9a-f]\{64\}\)\( .*\)\?$/\1/p' "$here/container-build.sh")
[ -n "$image" ] || { echo "Containerimage nicht gefunden" >&2; exit 1; }
"${UBOS_CONTAINER_TOOL:-docker}" run --rm --network none --cap-drop ALL --cap-add DAC_OVERRIDE --security-opt no-new-privileges \
  -v "$here/check-signatures.sh:/check-signatures.sh:ro" -v "$rpms:/rpms:ro" -v "$lock:/lock.json:ro" -v "$key:/key:ro" \
  -v "$check:/check:ro" -v "$here/../../deploy/appliance/rocky.json:/rocky.json:ro" \
  "$image" bash /check-signatures.sh --inside
