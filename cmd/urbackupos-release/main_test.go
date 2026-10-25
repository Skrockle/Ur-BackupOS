package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestInitializeSeparatesPrivateKeys(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native key-file permission setup not qualified on Windows")
	}
	dir := filepath.Join(t.TempDir(), "keys")
	var out bytes.Buffer
	if err := run([]string{"init", "--out", dir}, &out); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"root-private.key", "online-keys.key"} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0077 != 0 {
			t.Fatal("private key permissions", info.Mode())
		}
	}
	if err := run([]string{"init", "--out", dir}, &out); err == nil {
		t.Fatal("existing keys overwritten")
	}
	if bytes.Contains(out.Bytes(), []byte("targets")) {
		t.Fatal("private key data in output")
	}
}
