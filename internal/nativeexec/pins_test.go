package nativeexec

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// The recorded builds and the compiled pins have to name the same engines.
func TestPinsMatchTheRecordedBuilds(t *testing.T) {
	data, err := os.ReadFile("../../deploy/backends/profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	var recorded struct {
		Profiles, Previous []struct {
			Name    string `json:"name"`
			Version string `json:"upstream_version"`
			Digest  string `json:"binary_sha256"`
			Bytes   int64  `json:"binary_bytes"`
		}
	}
	if err = json.Unmarshal(data, &recorded); err != nil {
		t.Fatal(err)
	}
	var got []Restic
	for _, p := range append(recorded.Profiles, recorded.Previous...) {
		if p.Name != "restic" {
			continue
		}
		got = append(got, Restic{p.Version, p.Digest})
		if p.Bytes < 1 || p.Bytes > MaxProgramBytes {
			t.Fatal("program too large to be opened", p.Version)
		}
	}
	if !slices.Equal(got, Restics()) {
		t.Fatal(got, Restics())
	}
	for _, r := range Restics() {
		if !slices.Contains(ReadableRestics(), r.Version) {
			t.Fatal("backups of a running engine are not readable", r.Version)
		}
	}
}
