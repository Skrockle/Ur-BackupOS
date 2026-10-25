package updates

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestReviewUnknownNestedFilesSurviveCleanup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native activation not qualified")
	}
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	root := filepath.Join(privateTemp(t), "install")
	health := func(string, string, string) error { return nil }
	for v := int64(1); v <= 3; v++ {
		f, _ := BuildFeed(trust.Root, trust.OnlineKeys, v, strings.Repeat("a", 40), fixtureFiles(), now)
		if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(f), health); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(root, "releases"))
	var sentinels []string
	for _, e := range entries {
		p := filepath.Join(root, "releases", e.Name(), "foreign-data")
		if err := os.WriteFile(p, []byte("must survive"), 0600); err != nil {
			t.Fatal(err)
		}
		sentinels = append(sentinels, p)
	}
	f, _ := BuildFeed(trust.Root, trust.OnlineKeys, 4, strings.Repeat("a", 40), fixtureFiles(), now)
	result, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(f), health)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range sentinels {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("unknown nested file deleted; cleanup_pending=%v", result.CleanupPending)
		}
	}
}
func TestReviewFailedActivationKeepsPrevious(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native activation not qualified")
	}
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	root := filepath.Join(privateTemp(t), "install")
	health := func(string, string, string) error { return nil }
	for v := int64(1); v <= 2; v++ {
		f, _ := BuildFeed(trust.Root, trust.OnlineKeys, v, strings.Repeat("a", 40), fixtureFiles(), now)
		if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(f), health); err != nil {
			t.Fatal(err)
		}
	}
	previous, _ := os.Readlink(filepath.Join(root, "previous"))
	if err := os.WriteFile(filepath.Join(root, ".current-next"), []byte("unknown interruption state"), 0600); err != nil {
		t.Fatal(err)
	}
	f, _ := BuildFeed(trust.Root, trust.OnlineKeys, 3, strings.Repeat("a", 40), fixtureFiles(), now)
	if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(f), health); err == nil {
		t.Fatal("expected activation failure")
	}
	next, _ := os.Readlink(filepath.Join(root, "previous"))
	if next != previous {
		t.Fatal("failed activation replaced previous fallback with current release")
	}
}

func TestInterruptedActivationReconcilesFallback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native activation not qualified")
	}
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	root := filepath.Join(privateTemp(t), "install")
	health := func(string, string, string) error { return nil }
	for v := int64(1); v <= 2; v++ {
		feed, _ := BuildFeed(trust.Root, trust.OnlineKeys, v, strings.Repeat("a", 40), fixtureFiles(), now)
		if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(feed), health); err != nil {
			t.Fatal(err)
		}
	}
	previous, _ := os.Readlink(filepath.Join(root, "previous"))
	current, _ := os.Readlink(filepath.Join(root, "current"))
	// Persist intent and the first pointer operation, then end the process's
	// installation session before the current-pointer commit happened.
	install, err := openInstallation(root)
	if err != nil {
		t.Fatal(err)
	}
	journal := fmt.Sprintf(`{"current":%q,"previous":%q,"next":%q}`, current, previous, "releases/"+strings.Repeat("f", 64))
	if err := os.WriteFile(filepath.Join(root, "activation.json"), []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}
	if err = install.replaceLink("previous", current); err != nil {
		t.Fatal(err)
	}
	install.close()
	recovered, err := openInstallation(root)
	if err != nil {
		t.Fatal(err)
	}
	defer recovered.close()
	actual, err := recovered.pointer("previous")
	if err != nil || actual != previous {
		t.Fatal("restart did not restore previous fallback", err)
	}
	if _, err = os.Stat(filepath.Join(root, "activation.json")); !os.IsNotExist(err) {
		t.Fatal("reconciled journal retained")
	}
}

func TestCommittedActivationJournalReconcilesOnRestart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native activation not qualified")
	}
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	root := filepath.Join(privateTemp(t), "install")
	health := func(string, string, string) error { return nil }
	var paths []string
	for version := int64(1); version <= 3; version++ {
		feed, _ := BuildFeed(trust.Root, trust.OnlineKeys, version, strings.Repeat("a", 40), fixtureFiles(), now)
		result, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(feed), health)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, result.Current)
	}
	// The current commit happened but journal removal did not. Previous must
	// resolve to the immediately preceding current, not the older fallback.
	journal := fmt.Sprintf(`{"current":%q,"previous":%q,"next":%q}`, paths[1], paths[0], paths[2])
	if err := os.WriteFile(filepath.Join(root, "activation.json"), []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}
	install, err := openInstallation(root)
	if err != nil {
		t.Fatal(err)
	}
	defer install.close()
	current, _ := install.pointer("current")
	previous, _ := install.pointer("previous")
	if current != paths[2] || previous != paths[1] {
		t.Fatal("committed activation was mis-reconciled")
	}
}

func TestUnknownActivationOutcomeRemainsBlocked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native activation not qualified")
	}
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	root := filepath.Join(privateTemp(t), "install")
	feed, _ := BuildFeed(trust.Root, trust.OnlineKeys, 1, strings.Repeat("a", 40), fixtureFiles(), now)
	result, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(feed), func(string, string, string) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	journal := fmt.Sprintf(`{"current":%q,"previous":"","next":%q}`, "releases/"+strings.Repeat("e", 64), "releases/"+strings.Repeat("f", 64))
	path := filepath.Join(root, "activation.json")
	if err := os.WriteFile(path, []byte(journal), 0600); err != nil {
		t.Fatal(err)
	}
	if install, err := openInstallation(root); err == nil {
		install.close()
		t.Fatal("unknown outcome accepted")
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatal("unknown journal discarded")
	}
	current, _ := os.Readlink(filepath.Join(root, "current"))
	if current != result.Current {
		t.Fatal("unknown outcome changed current")
	}
}
