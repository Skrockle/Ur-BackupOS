#!/usr/bin/env bash
# Bringt den aktuellen Stand als Dev-Stand auf die Dev-VM.
#   scripts/dev-release.sh [--no-wait]
# Baut und unterschreibt nicht selbst: Das tut der Workflow appliance-dev.yml auf
# dem Gitea-Runner, dort liegt der Freigabeschluessel. Der Stand muss eingecheckt und
# im gleichnamigen Branch auf Gitea sein; dieses Skript pusht nichts.
#
# UBOS_GITEA_TOKEN_FILE  Token zum Starten (Standard ~/.config/ubos-gitea-token)
# UBOS_DEVICE            Adresse der Dev-VM (Standard https://192.168.1.173:9300)
# UBOS_DEVICE_CERT       Verzeichnis mit client.crt, client.key und ca.crt eines
#                        nur lesenden Zugangs. Ohne ihn endet das Skript nach dem
#                        Veroeffentlichen und sagt das.
set -euo pipefail
set +x
api=https://git.gozdzik.online/api/v1/repos/Justus/Ur-BackupOS
token_file=${UBOS_GITEA_TOKEN_FILE:-$HOME/.config/ubos-gitea-token}
device=${UBOS_DEVICE:-https://192.168.1.173:9300}
cert=${UBOS_DEVICE_CERT:-$HOME/.config/ubos-dev-device}
wait=1; [ "${1:-}" != --no-wait ] || wait=0
die() { echo "$*" >&2; exit 1; }

cd "$(git rev-parse --show-toplevel)"
[ -z "$(git status --porcelain)" ] || die "Es gibt nicht eingecheckte Aenderungen."
branch=$(git symbolic-ref --short HEAD) || die "Kein Branch ausgecheckt."
commit=$(git rev-parse HEAD)
git fetch -q origin "refs/heads/$branch" || die "Der Branch $branch ist nicht auf Gitea."
[ "$(git rev-parse FETCH_HEAD)" = "$commit" ] || die "Gitea hat im Branch $branch einen anderen Stand. Zuerst pushen."
[ -r "$token_file" ] || die "Kein Token: $token_file"

# Der Token steht nie auf einer Befehlszeile.
call() { printf 'header = "Authorization: token %s"\n' "$(<"$token_file")" | curl -fsS --proto =https --max-time 60 -K - -H 'Content-Type: application/json' "$@"; }
runs() { call "$api/actions/runs?event=workflow_dispatch&head_sha=$commit&limit=50"; }
pick() { python3 -I -c '
import json, sys
seen = set(sys.argv[1].split())
for run in json.load(sys.stdin).get("workflow_runs") or []:
    if run["path"].startswith("appliance-dev.yml@") and str(run["id"]) not in seen:
        print(run["id"], run["status"], run.get("conclusion") or "-")' "$1"; }

# Dev-Staende dieses Commits: Kennung und Name je Zeile.
builds() { call "$api/releases?pre-release=true&draft=false&limit=50" | python3 -I -c '
import json, sys
for r in json.load(sys.stdin):
    if r["tag_name"].startswith("appliance-") and r["target_commitish"] == sys.argv[1] and str(r["id"]) not in sys.argv[2].split():
        print(r["id"], r["tag_name"].removeprefix("appliance-"))' "$commit" "$1"; }

earlier=$(builds "" | cut -d' ' -f1 | tr '\n' ' ')
before=$(runs | pick "" | cut -d' ' -f1 | tr '\n' ' ')
start=$SECONDS
call -X POST "$api/actions/workflows/appliance-dev.yml/dispatches" -d "{\"ref\":\"refs/heads/$branch\"}" >/dev/null
echo "Gestartet: $branch, ${commit:0:12}"
last=""
while :; do
  sleep 5
  [ $((SECONDS - start)) -lt 5400 ] || die "Der Lauf ist nach 90 Minuten nicht fertig."
  line=$(runs | pick "$before" | tail -1) || continue
  [ -n "$line" ] || continue
  read -r id status conclusion <<<"$line"
  [ "$status" = "$last" ] || echo "$((SECONDS - start)) s: Lauf $id $status"
  last=$status
  # Das kleine Paket ist frueher da als das vollstaendige: Es zaehlt die
  # Veroeffentlichung, nicht das Ende des Laufs.
  name=$(builds "$earlier" | head -1 | cut -d' ' -f2) || name=""
  [ -z "$name" ] || break
  [ "$status" != completed ] || die "Lauf $id endete ohne Veroeffentlichung: $conclusion"
done
echo "$((SECONDS - start)) s: $name ist veroeffentlicht"
[ "$wait" = 1 ] || exit 0
for f in client.crt client.key ca.crt; do
  [ -r "$cert/$f" ] || { echo "Kein lesender Zugang zur Dev-VM ($cert/$f): Ob sie $name uebernommen hat, bitte auf der Seite Updates ansehen."; exit 0; }
done
while [ $((SECONDS - start)) -lt 7200 ]; do
  have=$(curl -fsS --max-time 10 --cacert "$cert/ca.crt" --cert "$cert/client.crt" --key "$cert/client.key" "$device/api/v1/status" 2>/dev/null |
    python3 -I -c 'import json, sys; print(json.load(sys.stdin)["build"]["commit"])' 2>/dev/null) || have=""
  if [ "$have" = "$commit" ]; then echo "$((SECONDS - start)) s: Die Dev-VM laeuft mit $name"; exit 0; fi
  sleep 5
done
die "Die Dev-VM meldet $name nach zwei Stunden nicht."
