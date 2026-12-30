#!/usr/bin/env bash
# Native browser administration probe with synthetic mTLS (Linux CI).
# Shared by Full CI (.github/workflows/ci-full.yml) and the Fast CI targeted
# browser tests (.github/workflows/ci.yml). Run from anywhere; the script
# anchors itself at the repository root because every path below is relative.
set -e
cd "$(dirname "$0")/.."

npm install --prefix .build/browser-tools --ignore-scripts --no-audit --no-fund playwright@1.62.1 axe-core@4.10.3
# System libraries only where the runner may install them (root or passwordless
# sudo); otherwise they must be preinstalled (`npx playwright install-deps`).
deps_flag=
if [ "$(id -u)" = 0 ] || sudo -n true 2>/dev/null; then deps_flag=--with-deps; fi
node .build/browser-tools/node_modules/playwright/cli.js install $deps_flag chromium
fixture_dir=$(mktemp -d)
export URBACKUPOS_BROWSER_FIXTURE="$fixture_dir/fixture.json"
go test ./internal/server -run '^TestBrowserLiveFixture$' -count=1 -timeout=3m > .build/browser-fixture.log 2>&1 &
fixture_pid=$!
trap 'touch "$URBACKUPOS_BROWSER_FIXTURE.stop"; wait "$fixture_pid"' EXIT
for attempt in {1..100}; do
  test -f "$URBACKUPOS_BROWSER_FIXTURE" && break
  kill -0 "$fixture_pid" || { cat .build/browser-fixture.log; exit 1; }
  sleep 0.1
done
test -f "$URBACKUPOS_BROWSER_FIXTURE"
export NODE_EXTRA_CA_CERTS
NODE_EXTRA_CA_CERTS=$(node -e 'process.stdout.write(JSON.parse(require("fs").readFileSync(process.env.URBACKUPOS_BROWSER_FIXTURE,"utf8")).ca)')
export NODE_PATH="$PWD/.build/browser-tools/node_modules"
node tools/browser-check.cjs "$URBACKUPOS_BROWSER_FIXTURE" "$PWD/.build/ui"
export URBACKUPOS_BROWSER_RESTORE_FIXTURE="$fixture_dir/restore.json"
go test ./internal/server -run '^TestBrowserRestoreLiveFixture$' -count=1 -timeout=3m > .build/browser-restore-fixture.log 2>&1 &
restore_pid=$!
trap 'touch "$URBACKUPOS_BROWSER_FIXTURE.stop" "$URBACKUPOS_BROWSER_RESTORE_FIXTURE.stop"; wait "$fixture_pid"; wait "$restore_pid"' EXIT
for attempt in {1..100}; do
  test -f "$URBACKUPOS_BROWSER_RESTORE_FIXTURE" && break
  kill -0 "$restore_pid" || { cat .build/browser-restore-fixture.log; exit 1; }
  sleep 0.1
done
test -f "$URBACKUPOS_BROWSER_RESTORE_FIXTURE"
NODE_EXTRA_CA_CERTS=$(node -e 'process.stdout.write(JSON.parse(require("fs").readFileSync(process.env.URBACKUPOS_BROWSER_RESTORE_FIXTURE,"utf8")).ca)')
node tools/browser-restore-check.cjs "$URBACKUPOS_BROWSER_RESTORE_FIXTURE" "$PWD/.build/ui/restore"
for catalog_mode in available queued expired; do
  export URBACKUPOS_BROWSER_CATALOG_FIXTURE="$fixture_dir/catalog-$catalog_mode.json"
  export URBACKUPOS_BROWSER_CATALOG_MODE="$catalog_mode"
  if test "$catalog_mode" = available; then export URBACKUPOS_BROWSER_CATALOG_MODE=""; fi
  go test ./internal/server -run '^TestBrowserCatalogLiveFixture$' -count=1 -timeout=3m > ".build/browser-catalog-$catalog_mode-fixture.log" 2>&1 &
  catalog_pid=$!
  trap 'touch "$URBACKUPOS_BROWSER_FIXTURE.stop" "$URBACKUPOS_BROWSER_RESTORE_FIXTURE.stop" "$URBACKUPOS_BROWSER_CATALOG_FIXTURE.stop"; wait "$fixture_pid"; wait "$restore_pid"; wait "$catalog_pid"' EXIT
  for attempt in {1..100}; do
    test -f "$URBACKUPOS_BROWSER_CATALOG_FIXTURE" && break
    kill -0 "$catalog_pid" || { cat ".build/browser-catalog-$catalog_mode-fixture.log"; exit 1; }
    sleep 0.1
  done
  test -f "$URBACKUPOS_BROWSER_CATALOG_FIXTURE"
  NODE_EXTRA_CA_CERTS=$(node -e 'process.stdout.write(JSON.parse(require("fs").readFileSync(process.env.URBACKUPOS_BROWSER_CATALOG_FIXTURE,"utf8")).ca)')
  node tools/browser-catalog-check.cjs "$URBACKUPOS_BROWSER_CATALOG_FIXTURE" "$PWD/.build/ui/catalog-$catalog_mode" "$catalog_mode"
  wait "$catalog_pid"
done
export URBACKUPOS_BROWSER_LAYOUT_FIXTURE="$fixture_dir/layout.json"
go test ./internal/server -run '^TestBrowserPoolLayoutLiveFixture$' -count=1 -timeout=3m > .build/browser-layout-fixture.log 2>&1 &
layout_pid=$!
trap 'touch "$URBACKUPOS_BROWSER_FIXTURE.stop" "$URBACKUPOS_BROWSER_RESTORE_FIXTURE.stop" "$URBACKUPOS_BROWSER_LAYOUT_FIXTURE.stop"; wait "$fixture_pid"; wait "$restore_pid"; wait "$layout_pid"' EXIT
for attempt in {1..100}; do
  test -f "$URBACKUPOS_BROWSER_LAYOUT_FIXTURE" && break
  kill -0 "$layout_pid" || { cat .build/browser-layout-fixture.log; exit 1; }
  sleep 0.1
done
test -f "$URBACKUPOS_BROWSER_LAYOUT_FIXTURE"
NODE_EXTRA_CA_CERTS=$(node -e 'process.stdout.write(JSON.parse(require("fs").readFileSync(process.env.URBACKUPOS_BROWSER_LAYOUT_FIXTURE,"utf8")).ca)')
node tools/browser-pool-layout-check.cjs "$URBACKUPOS_BROWSER_LAYOUT_FIXTURE" "$PWD/.build/ui/pool-layout"
