package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/storageprov"
)

func TestRustFSEnvReplacesInheritedCredentials(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "rustfs")
	if _, err := rustfsEnv(dir, nil); err == nil {
		t.Fatal("missing credentials must not start the engine")
	}
	var stderr bytes.Buffer
	if code := run([]string{"rustfs-run", dir, root, "server"}, &bytes.Buffer{}, &stderr); code != 1 {
		t.Fatalf("rustfs-run without credentials: %d", code)
	}
	if _, err := storageprov.InitRustFS(dir, filepath.Join(root, "ca.pem"), time.Now()); err != nil {
		t.Fatal(err)
	}
	env, err := rustfsEnv(dir, []string{"PATH=/usr/bin", "RUSTFS_ACCESS_KEY=rustfsadmin", "RUSTFS_SECRET_KEY=rustfsadmin"})
	if err != nil {
		t.Fatal(err)
	}
	// With credentials but bare slot directories the engine must not start.
	stderr.Reset()
	if code := run([]string{"rustfs-run", dir, root, "server"}, &bytes.Buffer{}, &stderr); code != 1 || !strings.Contains(stderr.String(), "s0") {
		t.Fatalf("rustfs-run on bare slots: %d %s", code, stderr.String())
	}
	if code := run([]string{"pool-ready", root}, &bytes.Buffer{}, &stderr); code != 1 {
		t.Fatalf("pool-ready on bare slots: %d", code)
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
