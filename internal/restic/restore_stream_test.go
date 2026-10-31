package restic

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"testing"
)

func testRestoreTar(t *testing.T, n nativeTreeNode, name string, body []byte, duplicate bool) []byte {
	t.Helper()
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	for i := 0; i < 1+boolInt(duplicate); i++ {
		h := &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: int64(n.Mode.Perm()), Size: int64(len(body)), Uid: int(*n.UID), Gid: int(*n.GID), ModTime: *n.ModTime, AccessTime: *n.AccessTime}
		if err := w.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}
func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
func TestRestoreTarRequiresCompleteExactCatalogAndNoTrailingData(t *testing.T) {
	n := catalogNode("file", "file")
	n.Size = 7
	catalog := &restoreCatalog{Entries: map[string]nativeTreeNode{"file": n}, Files: 1, Bytes: 7}
	data := testRestoreTar(t, n, "file", []byte("content"), false)
	compare := func(_ string, _ nativeTreeNode, r io.Reader) (string, error) {
		h := sha256.New()
		_, err := io.Copy(h, r)
		return hex.EncodeToString(h.Sum(nil)), err
	}
	result, err := compareRestoreTar(context.Background(), bytes.NewReader(data), catalog, compare)
	if err != nil || result.Files != 1 || result.Bytes != 7 || len(result.Digest) != 64 {
		t.Fatal("valid native-style stream rejected", err)
	}
	for _, kind := range []string{"truncated", "missing", "duplicate", "extra", "traversal", "wrong-size", "trailing", "unread-content"} {
		t.Run(kind, func(t *testing.T) {
			raw := data
			check := compare
			switch kind {
			case "truncated":
				raw = data[:len(data)/2]
			case "missing":
				raw = make([]byte, 1024)
			case "duplicate":
				raw = testRestoreTar(t, n, "file", []byte("content"), true)
			case "extra":
				raw = testRestoreTar(t, n, "extra", []byte("content"), false)
			case "traversal":
				raw = testRestoreTar(t, n, "../file", []byte("content"), false)
			case "wrong-size":
				raw = testRestoreTar(t, n, "file", []byte("changed!"), false)
			case "trailing":
				raw = append(append([]byte(nil), data...), 1)
			case "unread-content":
				check = func(string, nativeTreeNode, io.Reader) (string, error) { return "ignored", nil }
			}
			if _, err := compareRestoreTar(context.Background(), bytes.NewReader(raw), catalog, check); err == nil {
				t.Fatal("invalid restore stream accepted")
			}
		})
	}
	if _, err := compareRestoreTar(context.Background(), bytes.NewReader(nil), &restoreCatalog{Entries: map[string]nativeTreeNode{}}, compare); err == nil {
		t.Fatal("truncated empty archive accepted")
	}
}

func FuzzRestoreTarCatalog(f *testing.F) {
	n := catalogNode("file", "file")
	n.Size = 7
	catalog := &restoreCatalog{Entries: map[string]nativeTreeNode{"file": n}, Files: 1, Bytes: 7}
	var out bytes.Buffer
	w := tar.NewWriter(&out)
	if err := w.WriteHeader(&tar.Header{Name: "file", Typeflag: tar.TypeReg, Mode: int64(n.Mode.Perm()), Size: 7, Uid: int(*n.UID), Gid: int(*n.GID), ModTime: *n.ModTime, AccessTime: *n.AccessTime}); err != nil {
		f.Fatal(err)
	}
	if _, err := w.Write([]byte("content")); err != nil {
		f.Fatal(err)
	}
	if err := w.Close(); err != nil {
		f.Fatal(err)
	}
	f.Add(out.Bytes())
	f.Add(make([]byte, 1024))
	f.Add([]byte("not a native archive"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 1<<20 {
			return
		}
		facts, err := compareRestoreTar(context.Background(), bytes.NewReader(raw), catalog, func(_ string, _ nativeTreeNode, r io.Reader) (string, error) {
			h := sha256.New()
			_, err := io.Copy(h, r)
			return hex.EncodeToString(h.Sum(nil)), err
		})
		if err == nil && (facts.Entries != 1 || facts.Files != 1 || facts.Bytes != 7 || !digestID(facts.Digest)) {
			t.Fatal("archive escaped catalog bounds")
		}
	})
}
