package stateglue

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

func newState(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	s, err := state.Initialize(context.Background(), dir)
	if err != nil {
		t.Skip("native state unavailable:", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestGateDrainWaitsAndGivesUp(t *testing.T) {
	dir := newState(t)
	n := 2
	g := Gate{StateDir: dir, Poll: time.Millisecond, Active: func(context.Context) (int, error) { n--; return n, nil }}
	if err := g.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if closed, err := state.IntakeClosed(dir); !closed || err != nil {
		t.Fatal(closed, err)
	}
	if err := g.Drained(context.Background()); err != nil || n != 0 {
		t.Fatal(err, n)
	}
	stuck := Gate{StateDir: dir, Poll: time.Millisecond, Active: func(context.Context) (int, error) { return 1, nil }}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if err := stuck.Drained(ctx); err == nil {
		t.Fatal("drained although executions are active")
	}
	if err := (Gate{StateDir: dir}).Drained(context.Background()); err == nil {
		t.Fatal("drained without a way to count")
	}
	if err := g.Open(context.Background()); err != nil {
		t.Fatal(err)
	}
	if closed, _ := state.IntakeClosed(dir); closed {
		t.Fatal("still closed")
	}
}

func TestSnapshotsBackupVerifyRestoreRoundTrip(t *testing.T) {
	dir := newState(t)
	snaps := Snapshots{StateDir: dir, Dir: filepath.Join(t.TempDir(), "snaps")}
	if err := os.Mkdir(snaps.Dir, 0700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ref, err := snaps.Backup(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = snaps.Verify(ctx, ref); err != nil {
		t.Fatal(err)
	}
	// The "newer version" changes the state after the snapshot.
	s, err := state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CreateSource(ctx, state.Source{ID: "after", Kind: "linux"}); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if err = snaps.Restore(ctx, ref); err != nil {
		t.Fatal(err)
	}
	s, err = state.Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.CreateSource(ctx, state.Source{ID: "after", Kind: "linux"}); err != nil {
		t.Fatal("the source written after the snapshot survived the restore:", err)
	}
}

func TestSnapshotReferenceCannotEscape(t *testing.T) {
	snaps := Snapshots{StateDir: newState(t), Dir: t.TempDir()}
	for _, ref := range []string{"", "../x", "/etc", "snap-1/../../x", "snap-", "other"} {
		if snaps.Verify(context.Background(), ref) == nil || snaps.Restore(context.Background(), ref) == nil {
			t.Fatal("reference accepted:", ref)
		}
	}
}

func TestSnapshotDirectoryInsideStateIsRefusedAtBackup(t *testing.T) {
	dir := newState(t)
	for _, d := range []string{dir, filepath.Join(dir, "snaps")} {
		if _, err := (Snapshots{StateDir: dir, Dir: d}).Backup(context.Background()); err == nil {
			t.Fatal("backup into the state directory accepted:", d)
		}
	}
}

func TestSnapshotDirectoryThroughSymlinkIntoStateIsRefused(t *testing.T) {
	dir := newState(t)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := (Snapshots{StateDir: dir, Dir: link}).Backup(context.Background()); err == nil {
		t.Fatal("backup through a symlink into the state directory accepted")
	}
}
