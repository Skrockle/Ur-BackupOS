package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestVersionAndExplicitOptIn(t *testing.T) {
	var out bytes.Buffer
	if err := run([]string{"--version"}, &out); err != nil {
		t.Fatal(err)
	}
	var info struct {
		Component string `json:"component"`
	}
	if json.Unmarshal(out.Bytes(), &info) != nil || info.Component != "urbackupos-update" {
		t.Fatal(out.String())
	}
	file := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(file, []byte(`{"enabled":false,"install_dir":"/unused","trusted_root":"/unused"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"sync", "--config", file}, &out); err == nil {
		t.Fatal("implicit update enabled")
	}
}
