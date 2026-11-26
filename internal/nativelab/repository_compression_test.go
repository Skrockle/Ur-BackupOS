//go:build linux && amd64

package nativelab

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestNativeRepositoryCompressionIsolatesSavingsFromDedup(t *testing.T) {
	fixture := newLab(t)
	for _, kind := range []string{"compressible", "already-compressed"} {
		t.Run(kind, func(t *testing.T) {
			const size = 8 << 20
			payload := make([]byte, size)
			if _, err := rand.Read(payload); err != nil {
				t.Fatal(err)
			}
			if kind == "compressible" {
				// Unique chunks with mostly repeated bytes: savings must not be explained by dedup alone.
				for offset := 0; offset < len(payload); offset += 4096 {
					clear(payload[offset+256 : offset+4096])
				}
			} else {
				var compressed bytes.Buffer
				writer := gzip.NewWriter(&compressed)
				if _, err := writer.Write(payload); err != nil {
					t.Fatal(err)
				}
				if err := writer.Close(); err != nil {
					t.Fatal(err)
				}
				payload = compressed.Bytes()
			}
			root := filepath.Join(fixture.root, kind)
			source := filepath.Join(root, "source")
			if err := os.MkdirAll(source, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(source, "payload"), payload, 0600); err != nil {
				t.Fatal(err)
			}
			want, err := manifest(source)
			if err != nil {
				t.Fatal(err)
			}
			type sample struct {
				lab    nativeLab
				point  string
				growth int64
				packed uint64
			}
			measure := func(label, mode string) sample {
				t.Helper()
				l := fixture
				l.repo = filepath.Join(root, "repository-"+label)
				l.run(t, 0, "init", "--repository-version", "2")
				before := treeBytes(t, l.repo)
				result, err := parseSummary(l.run(t, 0, "backup", "--compression", mode, "--", source))
				if err != nil || result.TotalFiles != 1 || result.TotalBytes != uint64(len(payload)) || result.DataBlobs == 0 ||
					result.DataAdded < result.TotalBytes || result.DataPacked == 0 {
					t.Fatal("first backup must read one complete synthetic file without a dedup saving", err)
				}
				growth := treeBytes(t, l.repo) - before
				if growth <= 0 {
					t.Fatal("missing native repository growth")
				}
				t.Logf("%s: logical=%d raw=%d packed=%d repository-growth=%d data-blobs=%d", label, result.TotalBytes, result.DataAdded, result.DataPacked, growth, result.DataBlobs)
				return sample{l, result.SnapshotID, growth, result.DataPacked}
			}
			off, auto := measure("off", "off"), measure("auto", "auto")
			if err := os.Rename(source, filepath.Join(root, "offline-original")); err != nil {
				t.Fatal(err)
			}
			for _, s := range []sample{off, auto} {
				dest := s.lab.repo + "-restore"
				s.lab.run(t, 0, "restore", s.point+":"+source, "--target", dest, "--verify", "--overwrite", "never")
				got, err := manifest(dest)
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Fatal("native compression trial changed restored content or metadata", err)
				}
			}
			if kind == "compressible" {
				if auto.growth*2 >= off.growth || auto.packed*2 >= off.packed {
					t.Fatal("compression did not reduce both storage growth and native packed bytes by more than half")
				}
			} else if auto.growth*100 < off.growth*95 || auto.growth*100 > off.growth*105 ||
				auto.packed*100 < off.packed*95 || auto.packed*100 > off.packed*105 {
				t.Fatal("already compressed data unexpectedly changed size by over five percent")
			}
		})
	}
}
