package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/storageprov"
)

func TestRustFSEnvReplacesInheritedCredentials(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "rustfs")
	pool := filepath.Join(root, "pool.json")
	writePoolV1(t, pool)
	if _, err := rustfsEnv(dir, storageprov.StandardLayout(), nil); err == nil {
		t.Fatal("missing credentials must not start the engine")
	}
	var stderr bytes.Buffer
	if code := run([]string{"rustfs-run", dir, pool, root, "server"}, &bytes.Buffer{}, &stderr); code != 1 {
		t.Fatalf("rustfs-run without credentials: %d", code)
	}
	if _, err := storageprov.InitRustFS(dir, filepath.Join(root, "ca.pem"), time.Now()); err != nil {
		t.Fatal(err)
	}
	env, err := rustfsEnv(dir, storageprov.StandardLayout(), []string{"PATH=/usr/bin", "RUSTFS_ACCESS_KEY=rustfsadmin", "RUSTFS_SECRET_KEY=rustfsadmin", "RUSTFS_STORAGE_CLASS_STANDARD=EC:4", "RUSTFS_ERASURE_SET_DRIVE_COUNT=4", "RUSTFS_VOLUMES=/x"})
	if err != nil {
		t.Fatal(err)
	}
	// With credentials but bare slot directories the engine must not start.
	stderr.Reset()
	if code := run([]string{"rustfs-run", dir, pool, root, "server"}, &bytes.Buffer{}, &stderr); code != 1 || !strings.Contains(stderr.String(), "s0") {
		t.Fatalf("rustfs-run on bare slots: %d %s", code, stderr.String())
	}
	if code := run([]string{"pool-ready", pool, root}, &bytes.Buffer{}, &stderr); code != 1 {
		t.Fatalf("pool-ready on bare slots: %d", code)
	}
	if joined := strings.Join(env, " "); !strings.Contains(joined, "RUSTFS_STORAGE_CLASS_STANDARD=EC:2 RUSTFS_ERASURE_SET_DRIVE_COUNT=8") || strings.Contains(joined, "EC:4") || strings.Contains(joined, "COUNT=4") || strings.Contains(joined, "VOLUMES") {
		t.Fatalf("layout not taken from the pool: %v", env)
	}
	keys := 0
	for _, kv := range env {
		if strings.Contains(kv, "rustfsadmin") {
			t.Fatalf("inherited default credential kept: %v", env)
		}
		if strings.HasPrefix(kv, "RUSTFS_ACCESS_KEY=ubosadmin") || strings.HasPrefix(kv, "RUSTFS_SECRET_KEY=") {
			keys++
		}
	}
	if keys != 2 || env[0] != "PATH=/usr/bin" {
		t.Fatalf("environment %d keys", keys)
	}
}

func writePoolV1(t *testing.T, path string) {
	t.Helper()
	var slots []string
	for i := range 8 {
		slots = append(slots, fmt.Sprintf(`{"slot":"s%d","serial":"LAB%04d","luks_uuid":"0000000%d-2222-3333-4444-555555555555"}`, i, i, i))
	}
	if err := os.WriteFile(path, []byte(`{"format":"urbackupos-pool-v1","slots":[`+strings.Join(slots, ",")+`]}`), 0o600); err != nil {
		t.Fatal(err)
	}
}

// An unknown layout, or a second list of slots, keeps the engine off.
func TestRustFSRunNeedsOneClearLayout(t *testing.T) {
	root := t.TempDir()
	dir, pool := filepath.Join(root, "rustfs"), filepath.Join(root, "pool.json")
	if _, err := storageprov.InitRustFS(dir, filepath.Join(root, "ca.pem"), time.Now()); err != nil {
		t.Fatal(err)
	}
	writePoolV1(t, pool)
	var stderr bytes.Buffer
	if code := run([]string{"rustfs-run", dir, pool, root, "server", root + "/s0"}, &bytes.Buffer{}, &stderr); code != 1 || !strings.Contains(stderr.String(), "must not name") {
		t.Fatalf("slots on the command line: %d %s", code, stderr.String())
	}
	if err := os.WriteFile(pool, []byte(`{"format":"urbackupos-pool-v3","slots":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"rustfs-run", dir, pool, root, "server"}, {"pool-ready", pool, root}, {"pool-ready", filepath.Join(root, "none"), root}} {
		stderr.Reset()
		if code := run(args, &bytes.Buffer{}, &stderr); code != 1 || !strings.Contains(stderr.String(), "pool") && !strings.Contains(stderr.String(), "no such file") {
			t.Fatalf("%v: %d %s", args, code, stderr.String())
		}
	}
}
