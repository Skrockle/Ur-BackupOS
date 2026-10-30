//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestNativeBackupThroughHeldSourceDescriptor(t *testing.T) {
	l := newLab(t)
	source := filepath.Join(l.root, "source")
	if e := os.WriteFile(filepath.Join(source, "approved.txt"), []byte("synthetic-approved-content"), 0o600); e != nil {
		t.Fatal(e)
	}
	outside := filepath.Join(l.root, "outside")
	if e := os.Mkdir(outside, 0o700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(outside, "unapproved.txt"), []byte("synthetic-outside-content"), 0o600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, filepath.Join(source, "outside-link")); e != nil {
		t.Fatal(e)
	}
	want, e := manifest(source)
	if e != nil {
		t.Fatal(e)
	}
	held, e := os.Open(source)
	if e != nil {
		t.Fatal(e)
	}
	defer held.Close()
	l.run(t, 0, "init", "--repository-version", "2")
	if e = os.Rename(source, filepath.Join(l.root, "held-source")); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(source, 0o700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(source, "replacement.txt"), []byte("synthetic-replacement-content"), 0o600); e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	invocation, e := l.command(ctx, "backup", "--host", "native-lab", "--tag", "qualification", "--", "/proc/self/fd/4")
	if e != nil {
		t.Fatal(e)
	}
	defer invocation.reader.Close()
	invocation.cmd.ExtraFiles = append(invocation.cmd.ExtraFiles, held)
	if e = invocation.cmd.Run(); e != nil {
		t.Fatal("descriptor backup failed (output withheld)")
	}
	// The descriptor itself is a procfs symlink, not an acceptable source
	// directory. Never promote its successful exit to a completed file backup.
	if _, e = parseSummary(invocation.out.Bytes()); e == nil {
		t.Fatal("bare descriptor unexpectedly passed complete file backup checks")
	}
	decoder := json.NewDecoder(bytes.NewReader(invocation.out.Bytes()))
	var bareSummary backupSummary
	count := 0
	for {
		var event backupSummary
		e := decoder.Decode(&event)
		if e == io.EOF {
			break
		}
		if e != nil {
			t.Fatal("bare descriptor output invalid")
		}
		if event.MessageType == "summary" {
			bareSummary = event
			count++
		}
	}
	if count != 1 || !nativeID(bareSummary.SnapshotID) || bareSummary.TotalFiles != 0 || bareSummary.TotalBytes != 0 {
		t.Fatal("bare descriptor did not produce the expected zero-file symlink snapshot")
	}
	bare := l.snapshots(t)
	if len(bare) != 1 || bare[0].ID != bareSummary.SnapshotID {
		t.Fatal("bare descriptor snapshot missing")
	}
	// Explicit child paths traverse the held descriptor as an intermediate
	// directory. This proves only this fixed selection, not safe recursive
	// traversal under concurrent child-directory mutation.
	selected, e := l.command(ctx, "backup", "--host", "native-lab", "--tag", "qualification", "--", "/proc/self/fd/4/approved.txt", "/proc/self/fd/4/outside-link")
	if e != nil {
		t.Fatal(e)
	}
	defer selected.reader.Close()
	selected.cmd.ExtraFiles = append(selected.cmd.ExtraFiles, held)
	if e = selected.cmd.Run(); e != nil {
		t.Fatal("selected descriptor backup failed (output withheld)")
	}
	summary, e := parseSummary(selected.out.Bytes())
	if e != nil {
		t.Fatal(e)
	}
	if summary.TotalFiles != 1 {
		t.Fatal("descriptor backup included unexpected files", summary.TotalFiles)
	}
	var points []snapshot
	if e = json.Unmarshal(l.run(t, 0, "snapshots", summary.SnapshotID), &points); e != nil || len(points) != 1 || points[0].ID != summary.SnapshotID {
		t.Fatal("descriptor snapshot inventory invalid", e)
	}
	if len(points[0].Paths) != 2 {
		t.Fatal("ambiguous native descriptor source")
	}
	target := filepath.Join(l.root, "descriptor-restore")
	l.run(t, 0, "restore", summary.SnapshotID+":/proc/self/fd/4", "--target", target, "--verify", "--overwrite", "never")
	got, e := manifest(target)
	if e != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("descriptor restore escaped source or selected replacement", e)
	}
	t.Log("bare descriptor rejected as file backup; explicit children preserved original content and symlink after root replacement")
}
