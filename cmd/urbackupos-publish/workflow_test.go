package main

import (
	"os"
	"path"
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

// Each workflow knows its own key only, and a development tag starts neither
// the stable workflow nor the cleanup of the former dev-* releases.
func TestWorkflowsKeepTheChannelsApart(t *testing.T) {
	stable, dev := workflow(t, "appliance-release.yml"), workflow(t, "appliance-dev.yml")
	if strings.Contains(stable, "UBOS_DEV_") || strings.Contains(stable, "root-dev") || strings.Contains(stable, "--dev") {
		t.Error("the stable workflow knows the development channel")
	}
	if strings.Contains(dev, "UBOS_RELEASE_") {
		t.Error("the development workflow knows the stable key")
	}
	if on, _, _ := strings.Cut(dev, "\npermissions:"); !strings.HasSuffix(strings.TrimSpace(on), "on:\n  workflow_dispatch:") {
		t.Error("the development workflow starts by itself")
	}
	if strings.Count(dev, "secrets.UBOS_DEV_KEY }}") != 1 || strings.Count(dev, "secrets.") != 2 {
		t.Error("another step sees the key")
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
