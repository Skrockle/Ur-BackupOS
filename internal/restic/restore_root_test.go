package restic

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/testsupport"
)

func TestRestoreRootJournalBindsStartProcessAndMetadata(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private journal unsupported")
	}
	path := filepath.Join(testsupport.TempDir(t), "root-check")
	record := restoreRootRecord{1, strings.Repeat("a", 64), strings.Repeat("b", 64), strings.Repeat("c", 64)}
	const kind = "restic-restore-root-check-v1"
	if err := writeRestoreBundle(path, kind, "root.json", record); err != nil {
		t.Fatal(err)
	}
	if err := readRestoreRoot(path, kind, record); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"start", "process", "metadata"} {
		changed := record
		switch field {
		case "start":
			changed.StartDigest = strings.Repeat("0", 64)
		case "process":
			changed.ProcessDigest = strings.Repeat("0", 64)
		case "metadata":
			changed.MetadataDigest = strings.Repeat("0", 64)
		}
		if readRestoreRoot(path, kind, changed) == nil {
			t.Fatal("root proof rebound", field)
		}
	}
	if readRestoreRoot(path, "restic-restore-root-metadata-v1", record) == nil {
		t.Fatal("reservation counted as completion")
	}
	if writeRestoreBundle(path, kind, "root.json", record) == nil {
		t.Fatal("root prefix overwritten")
	}
	if err := os.WriteFile(filepath.Join(path, "unknown"), []byte("unknown evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	if readRestoreRoot(path, kind, record) == nil {
		t.Fatal("unknown root evidence ignored")
	}
}
