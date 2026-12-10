package restic

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/testsupport"
)

func abandonFixture(t *testing.T) (Config, string) {
	t.Helper()
	base := testsupport.TempDir(t)
	runtime := filepath.Join(base, "runtime")
	repo := filepath.Join(base, "repo")
	root := filepath.Join(testsupport.TempDir(t), "destination")
	for _, d := range []string{runtime, repo, filepath.Join(repo, "locks"), root} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	profile := filepath.Join(testsupport.TempDir(t), "profile")
	registration := restorebinding.Registration{ID: "restore-volume", PolicyID: "daily", SourceID: "nas-1", RepositoryID: "local-1", Root: root}
	if err := restorebinding.Initialize(profile, []restorebinding.Registration{registration}, []string{repo}); err != nil {
		t.Fatal(err)
	}
	registry, err := restorebinding.Open(profile, []string{repo})
	if err != nil {
		t.Fatal(err)
	}
	b, err := registry.Lookup("restore-volume", "daily")
	if err != nil {
		t.Fatal(err)
	}
	return Config{RuntimeDirectory: runtime, Bindings: []Binding{{PolicyID: "daily", RepositoryPath: repo}}, RestoreDestinations: []restorebinding.Binding{b}}, root
}

func TestAbandonRestoreFilesSetsAsideOnceAndKeepsData(t *testing.T) {
	c, root := abandonFixture(t)
	exec := strings.Repeat("ab", 16)
	journal := filepath.Join(c.RuntimeDirectory, "restore-target-"+exec)
	box := filepath.Join(root, "restore-"+exec)
	for _, d := range []string{journal, box} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(box, "data"), []byte("restored"), 0o600); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	// A published native lock means a worker may still run: refuse.
	lock := filepath.Join(c.Bindings[0].RepositoryPath, "locks", "x")
	if err := os.WriteFile(lock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := AbandonRestoreFiles(c, "restore-1", exec, "daily", "restore-volume", "lab", now); err == nil {
		t.Fatal("abandon with native lock")
	}
	os.Remove(lock)
	if _, err := AbandonRestoreFiles(c, "restore-1", exec, "other", "restore-volume", "lab", now); err == nil {
		t.Fatal("foreign policy accepted")
	}
	rec, err := AbandonRestoreFiles(c, "restore-1", exec, "daily", "restore-volume", "lab", now)
	if err != nil || !rec.Journal || !rec.Box {
		t.Fatal("abandon files", rec, err)
	}
	if _, err := os.Lstat(journal); !os.IsNotExist(err) {
		t.Fatal("journal still live")
	}
	if data, err := os.ReadFile(filepath.Join(root, "abandoned-"+exec, "data")); err != nil || string(data) != "restored" {
		t.Fatal("box data not kept", err)
	}
	raw, err := os.ReadFile(filepath.Join(c.RuntimeDirectory, "abandoned", exec, "abandon.json"))
	var got AbandonRecord
	if err != nil || json.Unmarshal(raw, &got) != nil || got.ExecutionID != exec || got.Reason != "lab" {
		t.Fatal("evidence missing", err)
	}
	again, err := AbandonRestoreFiles(c, "restore-1", exec, "daily", "restore-volume", "lab", now)
	if err != nil || !again.Journal || !again.Box {
		t.Fatal("repeat must be idempotent", again, err)
	}
}

func TestAbandonOrphanBoxOnlyWithoutJournal(t *testing.T) {
	c, root := abandonFixture(t)
	exec := strings.Repeat("cd", 16)
	if _, err := AbandonOrphanBox(c, exec, "lab", time.Now()); err == nil {
		t.Fatal("missing box accepted")
	}
	if err := os.Mkdir(filepath.Join(root, "restore-"+exec), 0o700); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(c.RuntimeDirectory, "restore-target-"+exec)
	if err := os.Mkdir(journal, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := AbandonOrphanBox(c, exec, "lab", time.Now()); err == nil {
		t.Fatal("box with journal treated as orphan")
	}
	os.Remove(journal)
	rec, err := AbandonOrphanBox(c, exec, "lab", time.Now())
	if err != nil || !rec.Box || rec.Journal || !rec.Orphan || rec.DestinationID != "restore-volume" {
		t.Fatal("orphan aside", rec, err)
	}
	if _, err := os.Lstat(filepath.Join(root, "abandoned-"+exec)); err != nil {
		t.Fatal("box not set aside", err)
	}
}
