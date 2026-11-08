package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"ur-backupos/internal/updates"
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

func TestDevelopmentSourceSelection(t *testing.T) {
	for _, tc := range []struct {
		name      string
		wantGitea bool
		wantError bool
	}{
		{"", false, false}, {"github", false, false}, {"gitea", true, false}, {"unknown", false, true},
	} {
		source, err := newDevelopmentSource(context.Background(), tc.name, "synthetic-token")
		if (err != nil) != tc.wantError {
			t.Fatalf("%q: %v", tc.name, err)
		}
		if err == nil {
			_, ok := source.(*updates.GiteaSource)
			if ok != tc.wantGitea {
				t.Fatalf("%q: incorrect source", tc.name)
			}
		}
	}
}
