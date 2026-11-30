#!/usr/bin/env bash
# Run the complete race suite once for shared/unknown paths. Browser probes
# are independent of the Go race suite and must still run when selected.
set -eu
changed=$(cat "${1:?changed-path list required}" 2>/dev/null || true)
run_state=0; run_jobs=0; run_restic=0; run_browser=0; run_all=0
if [ -z "$changed" ]; then
  run_all=1
else
  while IFS= read -r f; do
    case "$f" in
      internal/state/*) run_state=1 ;;
      internal/jobs/*) run_jobs=1 ;;
      internal/restic/*) run_restic=1 ;;
      internal/server/*|tools/browser-*) run_browser=1 ;;
      # Full CI runs critical paths after merge; they also need race coverage
      # on pull requests, before a merge can occur.
      internal/pki/*|internal/secrets/*|internal/updates/*|internal/witness/*|internal/agentgrant/*) run_all=1 ;;
      .github/*) echo "  $f: workflow configuration" ;;
      docs/*|*.md) echo "  $f: documentation-only" ;;
      *) run_all=1 ;;
    esac
  done <<CHANGED
$changed
CHANGED
fi
status=0
if [ "$run_all" = 1 ]; then
  echo 'Shared, critical, or unmapped paths: full race suite (fail-closed).'
  go test -race -count=1 -timeout=20m ./... || status=$?
else
  if [ "$run_state" = 1 ]; then
    echo 'internal/state changed: state race, persistence and recovery tests.'
    go test -race -count=1 -timeout=20m ./internal/state || status=$?
  fi
  if [ "$run_jobs" = 1 ]; then
    echo 'internal/jobs changed: job control, retry and race tests.'
    go test -race -count=1 -timeout=20m ./internal/jobs || status=$?
  fi
  if [ "$run_restic" = 1 ]; then
    echo 'internal/restic changed: backup, restore and recovery race tests.'
    go test -race -count=1 -timeout=20m ./internal/restic || status=$?
  fi
fi
if [ "$run_browser" = 1 ]; then
  echo 'internal/server or browser probes changed: server and browser integration tests.'
  go test -count=1 ./internal/server || status=$?
  bash tools/browser-probe.sh || status=$?
fi
exit "$status"
