package main

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"ur-backupos/internal/sysupdate"
)

func workflow(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile("../../.github/workflows/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// Both workflows sign with one key. The development workflow starts by hand
// only, signs nothing but development builds, shows the key to a single step
// and runs nothing after it. A development tag starts neither the stable
// workflow nor the cleanup of the former dev-* releases.
func TestWorkflowsKeepTheChannelsApart(t *testing.T) {
	stable, dev := workflow(t, "appliance-release.yml"), workflow(t, "appliance-dev.yml")
	const signs, checks = "scripts/image/sign-release.sh ", `sysrelease" verify `
	if strings.Contains(stable, "--dev") || !strings.Contains(stable, signs) || !strings.Contains(stable, checks) {
		t.Error("the stable workflow takes development builds")
	}
	for _, call := range []string{signs, checks} {
		if n := strings.Count(dev, call); n != 1 || strings.Count(dev, call+"--dev ") != n {
			t.Error("the development workflow takes stable versions:", call, n)
		}
	}
	if on, _, _ := strings.Cut(dev, "\npermissions:"); !strings.HasSuffix(strings.TrimSpace(on), "on:\n  workflow_dispatch:") {
		t.Error("the development workflow starts by itself")
	}
	_, job, _ := strings.Cut(dev, "\n  sign:\n")
	job, _, found := strings.Cut(job, "\n  publish:\n")
	before, step, _ := strings.Cut(job, "      - name: Sign\n")
	if !found || strings.Count(dev, "secrets.") != 2 || strings.Count(step, "secrets.UBOS_RELEASE_KEY }}") != 1 || strings.Count(step, "secrets.UBOS_RELEASE_KEY_PASSWORD }}") != 1 {
		t.Error("another step sees the key")
	}
	if strings.Contains(step, "\n      - ") || strings.Count(before, "\n      - ") != 3 || strings.Contains(before, "payload") || strings.Contains(before, "container-build") {
		t.Error("the signing job does more than it must")
	}
	m := regexp.MustCompile(`tags: \['([^']+)'\]`).FindStringSubmatch(stable)
	if m == nil {
		t.Fatal("no tag pattern")
	}
	if ok, err := path.Match(m[1], sysupdate.Tag("0.9.2")); err != nil || !ok {
		t.Fatal("the pattern is read wrongly", err)
	}
	tag := sysupdate.Tag("0.9.3-dev.1")
	if ok, _ := path.Match(m[1], tag); ok {
		t.Error("a development tag starts the stable workflow")
	}
	if regexp.MustCompile(`^dev-(\d+)-([0-9a-f]{12,40})$`).MatchString(tag) || !strings.Contains(workflow(t, "dev-release-cleanup.yml"), `^dev-(\d+)-([0-9a-f]{12,40})$`) {
		t.Error("the cleanup of the former releases takes development builds")
	}
}

// The kept inputs belong to one package set: a changed lock is fetched again,
// and what no build needs any more goes.
func TestDevInputsFollowTheLock(t *testing.T) {
	const script = "../../scripts/image/dev-inputs.sh"
	root, store := t.TempDir(), t.TempDir()
	image, locks := filepath.Join(root, "scripts/image"), filepath.Join(root, "deploy/appliance")
	write := func(file, text string) {
		t.Helper()
		err := os.MkdirAll(filepath.Dir(file), 0o700)
		if err == nil {
			err = os.WriteFile(file, []byte(text), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(image, "dev-inputs.sh"), string(data))
	fetched := filepath.Join(root, "fetched")
	fetch := "set -e\nmkdir \"$2\"\necho x >> '" + fetched + "'\necho loading\n"
	write(filepath.Join(image, "fetch-inputs.sh"), fetch)
	run := func(inputs string) (string, bool) {
		t.Helper()
		out, err := exec.Command("bash", filepath.Join(image, "dev-inputs.sh"), store, inputs, "https://example.org/releases/download/x").Output()
		return strings.TrimSpace(string(out)), err == nil
	}
	count := func(want int) {
		t.Helper()
		data, _ := os.ReadFile(fetched)
		if got := strings.Count(string(data), "x"); got != want {
			t.Fatalf("fetched %d times, want %d", got, want)
		}
	}
	only := func(dir string) {
		t.Helper()
		found, _ := filepath.Glob(filepath.Join(store, "inputs-*"))
		if len(found) != 1 || found[0] != dir {
			t.Fatal(found, dir)
		}
	}
	if _, ok := run("one"); ok {
		t.Fatal("went on without a lock")
	}
	lock := filepath.Join(locks, "bundle-lock-a.json")
	write(lock, "")
	if _, ok := run("one"); ok {
		t.Fatal("went on with an empty lock")
	}
	write(lock, "1")
	if _, ok := run("../one"); ok {
		t.Fatal("took a path for a name")
	}
	count(0)
	write(filepath.Join(store, "inputs-one", "rpms", "old"), "from before")
	write(filepath.Join(store, "kept", "0.9.4-dev.1.ubos"), "a package")
	first, ok := run("one")
	if !ok {
		t.Fatal("failed")
	}
	only(first)
	if again, ok := run("one"); !ok || again != first {
		t.Fatal(again)
	}
	count(1)
	write(lock, "2")
	second, ok := run("one")
	if !ok || second == first {
		t.Fatal("the old packages for a new lock", second)
	}
	only(second)
	third, ok := run("two")
	if !ok || third == second {
		t.Fatal(third)
	}
	only(third)
	count(3)
	// A transfer that broke off is not taken for the whole.
	write(lock, "3")
	write(filepath.Join(image, "fetch-inputs.sh"), "mkdir \"$2\"; exit 1\n")
	if _, ok := run("two"); ok {
		t.Fatal("half a transfer accepted")
	}
	write(filepath.Join(image, "fetch-inputs.sh"), fetch)
	last, ok := run("two")
	if !ok {
		t.Fatal("no second attempt")
	}
	only(last)
	count(4)
	if _, err := os.Stat(filepath.Join(store, "kept", "0.9.4-dev.1.ubos")); err != nil {
		t.Fatal("removed something else", err)
	}

	// The build uses a lock that the name of the directory depends on.
	build, err := os.ReadFile("../../scripts/image/build-image.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^lock=.*/deploy/appliance/(\S+)$`).FindSubmatch(build)
	if m == nil {
		t.Fatal("build-image.sh names no lock")
	}
	if ok, _ := path.Match("bundle-lock-*.json", string(m[1])); !ok {
		t.Fatalf("dev-inputs.sh does not know %s", m[1])
	}
	if !strings.Contains(workflow(t, "appliance-dev.yml"), "scripts/image/dev-inputs.sh") {
		t.Fatal("not used")
	}
}
