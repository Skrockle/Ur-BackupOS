package updates

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestInstallSwitchesWholeSetAndKeepsRollback(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows activation not qualified")
	}
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	root := filepath.Join(privateTemp(t), "install")
	health := func(string, string, string) error { return nil }
	first, _ := BuildFeed(trust.Root, trust.OnlineKeys, 1, strings.Repeat("a", 40), fixtureFiles(), now)
	if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(first), health); err != nil {
		t.Fatal(err)
	}
	old, _ := os.Readlink(filepath.Join(root, "current"))
	second, _ := BuildFeed(trust.Root, trust.OnlineKeys, 2, strings.Repeat("b", 40), fixtureFiles(), now)
	if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(second), health); err != nil {
		t.Fatal(err)
	}
	current, _ := os.Readlink(filepath.Join(root, "current"))
	previous, _ := os.Readlink(filepath.Join(root, "previous"))
	if current == old || previous != old {
		t.Fatal("activation or previous pointer lost")
	}
	if err := rollbackWithHealth(root, health); err != nil {
		t.Fatal(err)
	}
	restored, _ := os.Readlink(filepath.Join(root, "current"))
	if restored != old {
		t.Fatal("rollback did not restore whole set")
	}
	// A local rollback never rewinds the cached remote version floor.
	if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(first), health); err == nil {
		t.Fatal("local rollback reset antirollback")
	}
}

func TestHealthFailureNeverReplacesCurrent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows activation not qualified")
	}
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	root := filepath.Join(privateTemp(t), "install")
	first, _ := BuildFeed(trust.Root, trust.OnlineKeys, 1, strings.Repeat("a", 40), fixtureFiles(), now)
	ok := func(string, string, string) error { return nil }
	if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(first), ok); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Readlink(filepath.Join(root, "current"))
	second, _ := BuildFeed(trust.Root, trust.OnlineKeys, 2, strings.Repeat("b", 40), fixtureFiles(), now)
	failure := func(string, string, string) error { return errors.New("synthetic health failure") }
	if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(second), failure); err == nil {
		t.Fatal("failed health activated")
	}
	after, _ := os.Readlink(filepath.Join(root, "current"))
	if after != before {
		t.Fatal("healthy current lost")
	}
	if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(second), ok); err != nil {
		t.Fatal("retry failed", err)
	}
}

func TestInstallerRejectsForeignPrefix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows activation not qualified")
	}
	root := privateTemp(t)
	sentinel := filepath.Join(root, "keep")
	if err := os.WriteFile(sentinel, []byte("not update data"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := openInstallation(root); err == nil {
		t.Fatal("foreign directory adopted")
	}
	data, _ := os.ReadFile(sentinel)
	if string(data) != "not update data" {
		t.Fatal("foreign files touched")
	}
}

func TestInstallerRejectsMarkerSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native Unix path")
	}
	root := privateTemp(t)
	if err := os.WriteFile(filepath.Join(root, "copy"), []byte("urbackupos-development-installation-v1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("copy", filepath.Join(root, "installation.marker")); err != nil {
		t.Fatal(err)
	}
	if install, err := openInstallation(root); err == nil {
		install.close()
		t.Fatal("linked marker accepted")
	}
}

func TestInstallerLocksAndRecoversAfterClose(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native Unix path")
	}
	root := filepath.Join(privateTemp(t), "install")
	first, err := openInstallation(root)
	if err != nil {
		t.Fatal(err)
	}
	if second, err := openInstallation(root); err == nil {
		second.close()
		t.Fatal("concurrent installer accepted")
	}
	first.close()
	next, err := openInstallation(root)
	if err != nil {
		t.Fatal("lock did not release", err)
	}
	next.close()
}

func TestDevelopmentCopiesStayBounded(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native Unix path")
	}
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	root := filepath.Join(privateTemp(t), "install")
	for version := int64(1); version <= 5; version++ {
		feed, err := BuildFeed(trust.Root, trust.OnlineKeys, version, strings.Repeat("a", 40), fixtureFiles(), now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(feed), func(string, string, string) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	entries, err := os.ReadDir(filepath.Join(root, "releases"))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) > 3 {
		t.Fatal("unbounded development copies", len(entries))
	}
	if err := rollbackWithHealth(root, func(string, string, string) error { return nil }); err != nil {
		t.Fatal("previous release removed", err)
	}
}

func TestCleanupPreservesUnknownEntries(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native Unix path")
	}
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	root := filepath.Join(privateTemp(t), "install")
	feed, _ := BuildFeed(trust.Root, trust.OnlineKeys, 1, strings.Repeat("a", 40), fixtureFiles(), now)
	health := func(string, string, string) error { return nil }
	if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(feed), health); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "releases", "foreign")
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(feed), health)
	if err != nil || !result.CleanupPending {
		t.Fatal("unknown entry not reported", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "keep" {
		t.Fatal("foreign entry deleted")
	}
}

func TestInterruptedPointerCanResume(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("native Unix path")
	}
	now := time.Now().UTC()
	trust, _ := Initialize(now)
	root := filepath.Join(privateTemp(t), "install")
	feed, _ := BuildFeed(trust.Root, trust.OnlineKeys, 1, strings.Repeat("a", 40), fixtureFiles(), now)
	health := func(string, string, string) error { return nil }
	first, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(feed), health)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(first.Current, filepath.Join(root, ".current-next")); err != nil {
		t.Fatal(err)
	}
	newer, _ := BuildFeed(trust.Root, trust.OnlineKeys, 2, strings.Repeat("b", 40), fixtureFiles(), now)
	if _, err := syncWithHealth(root, trust.Root, "linux-amd64", memoryFeed(newer), health); err != nil {
		t.Fatal(err)
	}
}
