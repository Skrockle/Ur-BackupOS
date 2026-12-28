package slotimage

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"ur-backupos/internal/testsupport"
)

const big = 1 << 30

func write(t *testing.T, root, name, data string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(root, name)
	if err := os.WriteFile(p, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func source(t *testing.T) string {
	t.Helper()
	root := testsupport.TempDir(t)
	for _, d := range []string{"etc", "usr", "usr/bin", "usr-local", "boot"} {
		if err := os.Mkdir(filepath.Join(root, d), 0755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, root, "etc/fstab", "slot A", 0644)
	write(t, root, "etc/machine-id", "a", 0444)
	write(t, root, "etc/shadow", "", 0000|0400)
	write(t, root, "boot/vmlinuz", "kernel", 0600)
	write(t, root, "usr/bin/tool", "same", 0755|os.ModeSetuid)
	write(t, root, "usr/bin/twin", "same", 0755)
	write(t, root, "usr-local/x", "x", 0644)
	for name, target := range map[string]string{"bin": "usr/bin", "usr/bin/out": "/etc/passwd", "usr/bin/gone": "../../../nowhere"} {
		if err := os.Symlink(target, filepath.Join(root, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(filepath.Join(root, "boot"), 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(filepath.Join(root, "boot"), 0755) })
	return root
}

func pack(t *testing.T, root string) ([]byte, string) {
	t.Helper()
	var out bytes.Buffer
	digest, size, err := Pack(t.Context(), root, &out)
	if err != nil || size == 0 {
		t.Fatal(err)
	}
	return out.Bytes(), digest
}

func unpacked(t *testing.T) (string, []byte) {
	t.Helper()
	archive, digest := pack(t, source(t))
	root := testsupport.TempDir(t)
	t.Cleanup(func() { os.Chmod(filepath.Join(root, "boot"), 0755) })
	manifest, err := Unpack(t.Context(), bytes.NewReader(archive), root, "", digest, big)
	if err != nil {
		t.Fatal(err)
	}
	return root, manifest
}

func ownFiles(t *testing.T, root string) {
	t.Helper()
	write(t, root, "etc/fstab", "slot B", 0644)
	write(t, root, "etc/machine-id", "b", 0444)
}

func TestRoundTrip(t *testing.T) {
	root, manifest := unpacked(t)
	if Verify(t.Context(), root, manifest) == nil {
		t.Fatal("slot without its own files accepted")
	}
	ownFiles(t, root)
	if err := Verify(t.Context(), root, manifest); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "usr/bin/tool"))
	if err != nil || info.Mode() != 0755|os.ModeSetuid {
		t.Fatal(info, err)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "usr/bin/twin")); string(got) != "same" {
		t.Fatalf("shared content: %q", got)
	}
}

func TestPackIsRepeatable(t *testing.T) {
	root := source(t)
	a, first := pack(t, root)
	b, second := pack(t, root)
	if first != second || !bytes.Equal(a, b) {
		t.Fatal("same slot, different archive")
	}
}

func TestVerifyFindsEveryChange(t *testing.T) {
	for name, change := range map[string]func(root string) error{
		"content": func(r string) error { return os.WriteFile(filepath.Join(r, "usr/bin/twin"), []byte("evil"), 0755) },
		"mode":    func(r string) error { return os.Chmod(filepath.Join(r, "usr/bin/twin"), 0777) },
		"extra":   func(r string) error { return os.WriteFile(filepath.Join(r, "zz"), nil, 0600) },
		"missing": func(r string) error { return os.Remove(filepath.Join(r, "usr/bin/twin")) },
		"link": func(r string) error {
			return os.Rename(filepath.Join(r, "usr/bin/gone"), filepath.Join(r, "usr/bin/out"))
		},
		"own file replaced by a link": func(r string) error {
			p := filepath.Join(r, "etc/fstab")
			if err := os.Remove(p); err != nil {
				return err
			}
			return os.Symlink("shadow", p)
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, manifest := unpacked(t)
			ownFiles(t, root)
			if err := change(root); err != nil {
				t.Fatal(err)
			}
			if Verify(t.Context(), root, manifest) == nil {
				t.Fatal("changed slot accepted")
			}
		})
	}
}

func TestUnpackRefuses(t *testing.T) {
	archive, digest := pack(t, source(t))
	try := func(data []byte, digest string, limit int64) error {
		root := testsupport.TempDir(t)
		t.Cleanup(func() { os.Chmod(filepath.Join(root, "boot"), 0755) })
		_, err := Unpack(t.Context(), bytes.NewReader(data), root, "", digest, limit)
		return err
	}
	if try(archive, strings.Repeat("0", 64), big) == nil {
		t.Error("foreign manifest accepted")
	}
	if try(archive, digest, 3) == nil {
		t.Error("oversized release accepted")
	}
	if try(archive[:len(archive)/2], digest, big) == nil {
		t.Error("truncated archive accepted")
	}
	if try(rewrite(t, archive, func(name string, data []byte) []byte {
		if strings.HasPrefix(name, contentPrefix) && string(data) == "same" {
			return []byte("evil")
		}
		return data
	}, ""), digest, big) == nil {
		t.Error("changed content accepted")
	}
	if try(rewrite(t, archive, nil, "extra"), digest, big) == nil {
		t.Error("extra archive entry accepted")
	}
	full := testsupport.TempDir(t)
	write(t, full, "old", "", 0600)
	if _, err := Unpack(t.Context(), bytes.NewReader(archive), full, "", digest, big); err == nil {
		t.Error("filled slot accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Unpack(ctx, bytes.NewReader(archive), testsupport.TempDir(t), "", digest, big); err == nil {
		t.Error("cancelled call went on")
	}
}

func rewrite(t *testing.T, archive []byte, change func(string, []byte) []byte, extra string) []byte {
	t.Helper()
	in, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		t.Fatal(err)
	}
	r := tar.NewReader(in)
	var out bytes.Buffer
	z := gzip.NewWriter(&out)
	w := tar.NewWriter(z)
	put := func(name string, data []byte) {
		if err := w.WriteHeader(header(name, int64(len(data)))); err != nil {
			t.Fatal(err)
		}
		w.Write(data)
	}
	for {
		h, err := r.Next()
		if err == io.EOF {
			break
		}
		data, _ := io.ReadAll(r)
		if change != nil {
			data = change(h.Name, data)
		}
		put(h.Name, data)
	}
	if extra != "" {
		put(extra, nil)
	}
	w.Close()
	z.Close()
	return out.Bytes()
}

func TestManifestRules(t *testing.T) {
	sum := Digest(nil)
	root := Entry{Path: ".", Kind: kindDirectory, Mode: 0755}
	dir := Entry{Path: "a", Kind: kindDirectory, Mode: 0755}
	link := Entry{Path: "l", Kind: kindLink, Target: "/etc"}
	file := func(p string) Entry { return Entry{Path: p, Kind: kindFile, SHA256: sum} }
	if _, err := (Manifest{1, []Entry{root, dir, file("a/x"), file("b"), link}}).encode(); err != nil {
		t.Fatal(err)
	}
	for name, entries := range map[string][]Entry{
		"no root":            {dir},
		"below a link":       {root, link, file("l/passwd")},
		"parent missing":     {root, file("a/x")},
		"escape":             {root, file("../x")},
		"absolute":           {root, file("/x")},
		"not clean":          {root, dir, file("a//x")},
		"twice":              {root, file("b"), file("b")},
		"order":              {root, file("b"), file("a")},
		"slot file":          {root, {Path: "etc", Kind: kindDirectory}, file("etc/fstab")},
		"device":             {root, {Path: "x", Kind: "b"}},
		"mode":               {root, {Path: "x", Kind: kindDirectory, Mode: 1 << 13}},
		"digest":             {root, {Path: "x", Kind: kindFile, SHA256: "ab"}},
		"sizes differ":       {root, file("a"), {Path: "b", Kind: kindFile, SHA256: sum, Size: 4}},
		"directory and link": {root, {Path: "x", Kind: kindDirectory, Target: "y"}},
	} {
		if _, err := (Manifest{1, entries}).encode(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	good, _ := (Manifest{1, []Entry{root}}).encode()
	if _, err := Decode(append(slices.Clone(good), '\n')); err == nil {
		t.Error("non-canonical manifest accepted")
	}
}
