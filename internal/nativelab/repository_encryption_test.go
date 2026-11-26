//go:build linux && amd64

package nativelab

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Disable compression so absence of a plaintext marker is not explained by encoding it in zstd.
func TestNativeUncompressedRepositoryKeepsPlaintextOutOfPacks(t *testing.T) {
	l := newLab(t)
	const blockSize, blocks = 8140, 64
	marker := make([]byte, 40)
	if _, err := rand.Read(marker); err != nil {
		t.Fatal(err)
	}
	plain := make([]byte, blockSize*blocks)
	if _, err := rand.Read(plain); err != nil {
		t.Fatal(err)
	}
	for offset := 0; offset < len(plain); offset += blockSize {
		copy(plain[offset:], marker)
	}
	source := filepath.Join(l.root, "source")
	path := filepath.Join(source, "payload.bin")
	if err := os.WriteFile(path, plain, 0600); err != nil {
		t.Fatal(err)
	}
	positive, err := os.ReadFile(path)
	if err != nil || bytes.Count(positive, marker) != blocks {
		t.Fatal("plaintext marker control failed")
	}
	l.run(t, 0, "init", "--repository-version", "2")
	summary, err := parseSummary(l.run(t, 0, "backup", "--compression", "off", "--", source))
	if err != nil || summary.SnapshotID == "" {
		t.Fatal("native backup did not commit")
	}
	var packs int
	var packBytes int64
	if err = filepath.WalkDir(l.repo, func(p string, ent os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ent.IsDir() {
			return nil
		}
		info, err := ent.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() || info.Size() > 4<<20 {
			return errors.New("unexpected fixture repository file")
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if bytes.Contains(raw, marker) {
			return errors.New("plaintext marker found in repository")
		}
		rel, err := filepath.Rel(l.repo, p)
		if err != nil {
			return err
		}
		if filepath.Dir(filepath.Dir(rel)) == "data" {
			packs++
			packBytes += info.Size()
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if packs == 0 || packBytes < int64(len(plain)) {
		t.Fatal("uncompressed payload not represented in repository packs")
	}
	if err = os.Rename(source, filepath.Join(l.root, "offline-original")); err != nil {
		t.Fatal(err)
	}
	wrong := l
	wrong.password = append([]byte(nil), l.password...)
	defer clear(wrong.password)
	wrong.password[0] ^= 1
	ref := summary.SnapshotID + ":" + source
	refused := filepath.Join(l.root, "refused")
	wrong.run(t, 12, "restore", ref, "--target", refused, "--verify")
	if _, err = os.Lstat(refused); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("wrong key created a destination")
	}
	restored := filepath.Join(l.root, "restored")
	l.run(t, 0, "restore", ref, "--target", restored, "--verify")
	result, err := os.ReadFile(filepath.Join(restored, "payload.bin"))
	if err != nil || !bytes.Equal(result, plain) {
		t.Fatal("uncompressed repository did not restore the original bytes")
	}
	t.Logf("compression off: source=%d bytes, packs=%d bytes (%d files), no plaintext marker, wrong key refused before destination, verified exact restore", len(plain), packBytes, packs)
}
