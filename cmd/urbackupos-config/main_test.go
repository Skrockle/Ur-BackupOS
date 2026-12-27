//go:build linux

package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"filippo.io/age"

	"ur-backupos/internal/configbackup"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHandle(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	id, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		change func(l layout)
		reason string
	}{
		"good":            {func(layout) {}, ""},
		"no request":      {func(l layout) { os.Remove(filepath.Join(l.spool, "request.json")) }, "request"},
		"foreign request": {func(l layout) { write(t, filepath.Join(l.spool, "request.json"), `{"actor":"admin","path":"/etc"}`) }, "request"},
		"old request": {func(l layout) {
			write(t, filepath.Join(l.spool, "request.json"), `{"actor":"admin","at":"2026-12-27T09:50:00Z"}`)
		}, "request"},
		"no recipient": {func(l layout) { os.Remove(filepath.Join(l.root, "rescue/recipient.txt")) }, "recipient"},
		"no snapshot":  {func(l layout) { os.RemoveAll(filepath.Join(l.dir, "state")) }, "content"},
		"linked snapshot": {func(l layout) {
			path := filepath.Join(l.dir, "state/state.db")
			os.Remove(path)
			os.Symlink("/etc/passwd", path)
		}, "content"},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			l := layout{root, filepath.Join(root, "config"), filepath.Join(root, "spool"), t.TempDir()}
			for file, content := range map[string]string{"server/server.json": "{}", "server/vault-key/identity.txt": "v", "rescue/recipient.txt": id.Recipient().String() + "\n", "config/state/state.db": "copy", "config/backup.age": "earlier", "spool/request.json": `{"actor":"admin","at":"2026-12-27T09:59:59Z"}`} {
				write(t, filepath.Join(root, file), content)
			}
			c.change(l)
			code := run([]string{"handle"}, l, func() time.Time { return now }, io.Discard)
			data, err := os.ReadFile(filepath.Join(l.dir, "status.json"))
			var st configbackup.Status
			if err != nil || json.Unmarshal(data, &st) != nil {
				t.Fatal(err)
			}
			if _, err = os.Lstat(filepath.Join(l.dir, "state")); !os.IsNotExist(err) {
				t.Error("copy of the state left behind")
			}
			if rest, _ := filepath.Glob(filepath.Join(l.dir, "backup.age.*")); len(rest) != 0 {
				t.Error("part left behind", rest)
			}
			if c.reason != "" {
				if code != 1 || st.State != configbackup.Failed || st.Reason != c.reason {
					t.Fatalf("%d %+v", code, st)
				}
				return
			}
			f, err := os.Open(filepath.Join(l.dir, "backup.age"))
			if err != nil || code != 0 || st.State != configbackup.Done || st.Actor != "admin" {
				t.Fatalf("%v %d %+v", err, code, st)
			}
			defer f.Close()
			info, _ := f.Stat()
			if info.Size() != st.Size {
				t.Fatal("size")
			}
			if _, err = configbackup.Extract(f, id.String(), filepath.Join(t.TempDir(), "out")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
