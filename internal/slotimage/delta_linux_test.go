package slotimage

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/testsupport"
)

// small is a new slot, its small archive and the running slot that this one
// builds on.
func small(t *testing.T) (running string, archive []byte, digest string) {
	t.Helper()
	running = source(t)
	write(t, running, "usr/bin/kept", strings.Repeat("kept", 1000), 0755)
	write(t, running, "usr/bin/setting", "setting", 0644)
	old, oldDigest := pack(t, running)
	next := source(t)
	write(t, next, "usr/bin/kept", strings.Repeat("kept", 1000), 0700)
	write(t, next, "usr/bin/tool", "newer", 0755)
	write(t, next, "etc/setting", "setting", 0644)
	full, digest := pack(t, next)
	var out bytes.Buffer
	base, err := Delta(t.Context(), bytes.NewReader(full), bytes.NewReader(old), &out)
	if err != nil || base != oldDigest {
		t.Fatal(base, err)
	}
	return running, out.Bytes(), digest
}

func names(t *testing.T, archive []byte) (out []string) {
	rewrite(t, archive, func(name string, data []byte) []byte {
		out = append(out, name+" "+string(data[:min(len(data), 10)]))
		return data
	}, "")
	return out
}

func TestSmallArchive(t *testing.T) {
	running, archive, digest := small(t)
	got := strings.Join(names(t, archive), "\n")
	if strings.Contains(got, "kept") || strings.Contains(got, "same") || !strings.Contains(got, "newer") || !strings.Contains(got, "kernel") || !strings.Contains(got, "setting") {
		t.Fatal("wrong contents left out:\n" + got)
	}
	if err := CheckBase(t.Context(), bytes.NewReader(archive), running, digest); err != nil {
		t.Fatal(err)
	}
	root := testsupport.TempDir(t)
	t.Cleanup(func() { os.Chmod(filepath.Join(root, "boot"), 0755) })
	manifest, err := Unpack(t.Context(), bytes.NewReader(archive), root, running, digest, big)
	if err != nil {
		t.Fatal(err)
	}
	ownFiles(t, root)
	if err = Verify(t.Context(), root, manifest); err != nil {
		t.Fatal(err)
	}
}

func TestSmallArchiveRefuses(t *testing.T) {
	try := func(t *testing.T, archive []byte, base, digest string) error {
		root := testsupport.TempDir(t)
		t.Cleanup(func() { os.Chmod(filepath.Join(root, "boot"), 0755) })
		_, err := Unpack(t.Context(), bytes.NewReader(archive), root, base, digest, big)
		return err
	}
	for name, change := range map[string]func(string) error{
		"content": func(p string) error { return os.WriteFile(p, []byte(strings.Repeat("evil", 1000)), 0755) },
		"longer":  func(p string) error { return os.WriteFile(p, []byte(strings.Repeat("kept", 1001)), 0755) },
		"missing": os.Remove,
		"link": func(p string) error {
			return errors.Join(os.Rename(p, p+"2"), os.Symlink(p+"2", p))
		},
	} {
		t.Run(name, func(t *testing.T) {
			running, archive, digest := small(t)
			if err := change(filepath.Join(running, "usr/bin/kept")); err != nil {
				t.Fatal(err)
			}
			if err := CheckBase(t.Context(), bytes.NewReader(archive), running, digest); !errors.Is(err, ErrBase) {
				t.Error("found before writing:", err)
			}
			if err := try(t, archive, running, digest); !errors.Is(err, ErrBase) {
				// A longer file is cut to its size and then complete.
				if name != "longer" || err != nil {
					t.Error("found while writing:", err)
				}
			}
		})
	}
	running, archive, digest := small(t)
	if try(t, archive, "", digest) == nil {
		t.Error("small archive accepted as a complete one")
	}
	full, fullDigest := pack(t, source(t))
	if try(t, full, running, fullDigest) == nil || CheckBase(t.Context(), bytes.NewReader(full), running, fullDigest) == nil {
		t.Error("complete archive accepted as a small one")
	}
	if CheckBase(t.Context(), bytes.NewReader(archive), running, strings.Repeat("0", 64)) == nil {
		t.Error("foreign manifest accepted")
	}
	for name, reuse := range map[string]func(string) string{
		"outside usr":  func(s string) string { return strings.ReplaceAll(s, "usr/bin/", "etc/") },
		"escape":       func(s string) string { return strings.ReplaceAll(s, "usr/bin/", "usr/../etc/") },
		"unknown file": func(s string) string { return `{"` + strings.Repeat("0", 64) + `":"usr/bin/kept",` + s[1:] },
		"too few":      func(string) string { return "{}" },
		"no list":      func(string) string { return "null!" },
	} {
		changed := rewrite(t, archive, func(n string, data []byte) []byte {
			if n == reuseName {
				return []byte(reuse(string(data)))
			}
			return data
		}, "")
		if try(t, changed, running, digest) == nil {
			t.Error(name, "accepted")
		}
	}
	if try(t, rewrite(t, archive, nil, "extra"), running, digest) == nil {
		t.Error("extra archive entry accepted")
	}
}
