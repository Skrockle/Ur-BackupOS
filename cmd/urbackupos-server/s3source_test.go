package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"ur-backupos/internal/rustfsiam"
)

func TestMaintenanceKeyFileForms(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("private file checks unqualified")
	}
	dir := t.TempDir()
	for name, content := range map[string]string{"plain": "rootuser\nrootsecret1\n", "named": "RUSTFS_ACCESS_KEY=rootuser\nRUSTFS_SECRET_KEY = rootsecret1\n\n"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		access, secret, err := rustfsiam.ReadKeyFile(path)
		if err != nil || string(access) != "rootuser" || string(secret) != "rootsecret1" {
			t.Fatalf("%s: %q %q %v", name, access, secret, err)
		}
	}
	bad := filepath.Join(dir, "bad")
	os.WriteFile(bad, []byte("onlyone\n"), 0o600)
	if _, _, err := rustfsiam.ReadKeyFile(bad); err == nil {
		t.Fatal("single line accepted")
	}
}

func TestS3SourceProvisionRejectsRelativePaths(t *testing.T) {
	var out bytes.Buffer
	if err := run(context.Background(), []string{"s3-source-provision", "--dir", "state", "--request", "/r.json", "--maintenance-key", "/k"}, &out); err == nil || out.Len() != 0 {
		t.Fatalf("relative state accepted: %v %q", err, out.String())
	}
}
