package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/testsupport"
)

func TestKeysAndSigning(t *testing.T) {
	dir := testsupport.TempDir(t)
	p := func(name string) string { return filepath.Join(dir, name) }
	put := func(name, data string) {
		if err := os.WriteFile(p(name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	call := func(args ...string) error { return run(t.Context(), args, io.Discard) }
	put("pass", "a long test passphrase\n")
	put("wrong", "another test passphrase\n")
	if err := call("init", "--out", p("keys"), "--passphrase-file", p("pass")); err != nil {
		t.Fatal(err)
	}
	if err := call("replace-release-key", "--keys", p("keys"), "--out", p("next"), "--passphrase-file", p("pass")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(p("release"), 0700); err != nil {
		t.Fatal(err)
	}
	d := strings.Repeat("ab", 32)
	data, _ := json.Marshal(sysupdate.Release{Schema: 1, Product: "urbackupos-appliance", Version: 2, Name: "1.0.2", Commit: d[:40], MinimumVersion: 1, StateSchema: 9, Restic: d, RustFS: d, Manifest: d, Unpacked: 1})
	put("release/release.json", string(data))
	put("release/slot.tar.gz", "archive")
	if call("sign", "--keys", p("next"), "--release", p("release"), "--out", p("bad"), "--passphrase-file", p("wrong")) == nil {
		t.Fatal("wrong passphrase accepted")
	}
	if err := call("sign", "--keys", p("next"), "--release", p("release"), "--out", p("update.ubos"), "--passphrase-file", p("pass")); err != nil {
		t.Fatal(err)
	}
	root, err := os.ReadFile(p("keys/appliance-root.json"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(p("update.ubos"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	pkg, err := sysupdate.Open(f, root, time.Now())
	if err != nil || pkg.Release.Version != 2 || pkg.Finish() != nil {
		t.Fatal(err)
	}
}
