package updates

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestNativeProgramSet(t *testing.T) {
	if os.Getenv("URBACKUPOS_NATIVE_UPDATE_TEST") != "1" {
		t.Skip("explicit native build/integration opt-in")
	}
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native activation not qualified")
	}
	repo, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	revision := exec.Command("git", "rev-parse", "HEAD")
	revision.Dir = repo
	commitBytes, err := revision.Output()
	if err != nil {
		t.Fatal(err)
	}
	commit := strings.TrimSpace(string(commitBytes))
	dir := privateTemp(t)
	files := fixtureFiles()
	platform := runtime.GOOS + "-" + runtime.GOARCH
	for _, component := range Components() {
		binary := filepath.Join(dir, component)
		cmd := exec.Command(filepath.Join(runtime.GOROOT(), "bin", "go"), "build", "-trimpath", "-buildvcs=true", "-o", binary, "./cmd/"+component)
		cmd.Dir = repo
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("native build: %v %s", err, output)
		}
		data, err := os.ReadFile(binary)
		if err != nil {
			t.Fatal(err)
		}
		name, _ := TargetName(component, platform)
		files[name] = data
	}
	now := time.Now().UTC()
	trust, err := Initialize(now)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dir, "installation")
	for version := int64(1); version <= 2; version++ {
		feed, err := BuildFeed(trust.Root, trust.OnlineKeys, version, commit, files, now)
		if err != nil {
			t.Fatal(err)
		}
		result, err := Sync(root, trust.Root, platform, memoryFeed(feed))
		if err != nil {
			t.Fatal("native verification/activation", err)
		}
		if !result.Changed {
			t.Fatal("native release did not activate")
		}
	}
	config := filepath.Join(dir, "update.json")
	public := filepath.Join(dir, "root.json")
	if err := os.WriteFile(public, trust.Root, 0600); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(map[string]any{"enabled": true, "install_dir": root, "trusted_root": public, "token_file": ""})
	if err := os.WriteFile(config, encoded, 0600); err != nil {
		t.Fatal(err)
	}
	old, _ := os.Readlink(filepath.Join(root, "previous"))
	cmd := exec.Command(filepath.Join(root, "current", "urbackupos-update"), "rollback", "--config", config)
	// A synthetic marker must not be needed for offline recovery.
	cmd.Env = append(os.Environ(), "GH_TOKEN=synthetic-secret-not-needed")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("native offline rollback: %v %s", err, output)
	}
	if bytes.Contains(output, []byte("synthetic-secret")) {
		t.Fatal("credential leaked")
	}
	current, _ := os.Readlink(filepath.Join(root, "current"))
	if current != old {
		t.Fatal("native rollback pointer mismatch")
	}
	bad, _ := BuildFeed(trust.Root, trust.OnlineKeys, 3, strings.Repeat("f", 40), files, now)
	if _, err = Sync(root, trust.Root, platform, memoryFeed(bad)); err == nil {
		t.Fatal("native build-identity mismatch accepted")
	}
	unchanged, _ := os.Readlink(filepath.Join(root, "current"))
	if unchanged != old {
		t.Fatal("failed native health replaced current")
	}
}
