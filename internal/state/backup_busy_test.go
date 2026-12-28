package state

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

// The daily copy of the settings must not keep jobs and computers waiting:
// the state stays usable, and the copy shows one moment only.
func TestBackupLeavesTheStateUsable(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	before, err := s.Snapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	steps, closed := 0, make(chan error, 1)
	s.copying = func() {
		steps++
		if steps == 1 {
			short, cancel := context.WithTimeout(ctx, time.Second)
			defer cancel()
			if err := s.CreateSource(short, Source{ID: "meanwhile", Kind: "linux"}); err != nil {
				t.Error("state blocked by its copy:", err)
			}
			if now, err := s.Snapshot(short); err != nil || len(now.Sources) != len(before.Sources)+1 {
				t.Error("change during the copy not visible:", err)
			}
			go func() { closed <- s.Close() }()
			return
		}
		select {
		case <-closed:
			t.Error("state closed under a running copy")
			closed <- nil
		case <-time.After(10 * time.Millisecond):
		}
	}
	dest := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(ctx, dest); err != nil {
		t.Fatal(err)
	}
	if steps < 2 {
		t.Fatal("fixture too small for a change during the copy")
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	copied, err := Open(ctx, dest)
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	after, err := copied.Snapshot(ctx)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("copy mixes two moments", err)
	}
}
