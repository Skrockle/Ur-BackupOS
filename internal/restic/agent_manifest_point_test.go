package restic

import (
	"errors"
	"strings"
	"testing"

	"ur-backupos/internal/backuptags"
)

func manifestSnapshot(t *testing.T, id string, mutate func(*Snapshot)) Snapshot {
	t.Helper()
	tags, err := backuptags.NewManifest(strings.Repeat("9", 32), "daily", "job", strings.Repeat("a", 32))
	if err != nil {
		t.Fatal(err)
	}
	s := Snapshot{ID: id, Tree: strings.Repeat("1", 64), Hostname: "source", Paths: []string{"/runtime/source-manifest-" + strings.Repeat("a", 32)}, Tags: tags, ProgramVersion: "restic " + Version}
	if mutate != nil {
		mutate(&s)
	}
	return s
}

func TestFindManifestPointRequiresExactlyOneAttributedManifest(t *testing.T) {
	b := Binding{PolicyID: "daily", SourceID: "source"}
	instance, execution := strings.Repeat("9", 32), strings.Repeat("a", 32)
	first, second := strings.Repeat("2", 64), strings.Repeat("3", 64)
	raw := map[string]string{first: strings.Repeat("e", 64), second: strings.Repeat("f", 64)}
	good := manifestSnapshot(t, first, nil)
	if got, _, err := findManifestPoint(instance, b, "job", execution, []Snapshot{good}, raw); err != nil || got.SnapshotID != first || got.SnapshotDigest != raw[first] {
		t.Fatal("single attributed manifest refused", err)
	}
	if _, _, err := findManifestPoint(instance, b, "job", execution, nil, raw); !errors.Is(err, ErrUncertain) {
		t.Fatal("missing manifest accepted", err)
	}
	if _, _, err := findManifestPoint(instance, b, "job", execution, []Snapshot{good, manifestSnapshot(t, second, nil)}, raw); !errors.Is(err, ErrUncertain) {
		t.Fatal("duplicate manifest accepted", err)
	}
	for name, mutate := range map[string]func(*Snapshot){
		"foreign-host": func(s *Snapshot) { s.Hostname = "other" },
		"wrong-name":   func(s *Snapshot) { s.Paths = []string{"/runtime/source-manifest-" + strings.Repeat("b", 32)} },
		"two-paths":    func(s *Snapshot) { s.Paths = append(s.Paths, "/other") },
		"relative":     func(s *Snapshot) { s.Paths = []string{"source-manifest-" + execution} },
	} {
		if _, _, err := findManifestPoint(instance, b, "job", execution, []Snapshot{manifestSnapshot(t, first, mutate)}, raw); !errors.Is(err, ErrIdentity) {
			t.Fatal(name, "malformed manifest point accepted", err)
		}
	}
	// A manifest of another execution, job or instance is never adopted.
	for name, mutate := range map[string]func(*Snapshot){
		"other-execution": func(s *Snapshot) {
			s.Tags, _ = backuptags.NewManifest(instance, "daily", "job", strings.Repeat("b", 32))
		},
		"other-job": func(s *Snapshot) { s.Tags, _ = backuptags.NewManifest(instance, "daily", "other", execution) },
		"other-instance": func(s *Snapshot) {
			s.Tags, _ = backuptags.NewManifest(strings.Repeat("8", 32), "daily", "job", execution)
		},
	} {
		if _, _, err := findManifestPoint(instance, b, "job", execution, []Snapshot{manifestSnapshot(t, first, mutate)}, raw); !errors.Is(err, ErrUncertain) {
			t.Fatal(name, "foreign manifest adopted", err)
		}
	}
}

func TestParseSnapshotsAdmitsOnlyDataAndManifestAttribution(t *testing.T) {
	data := manifestSnapshot(t, strings.Repeat("2", 64), func(s *Snapshot) { s.Tags = s.Tags[:4] })
	manifest := manifestSnapshot(t, strings.Repeat("3", 64), nil)
	if !manifest.isManifest() || data.isManifest() {
		t.Fatal("snapshot kinds confused")
	}
	odd := manifestSnapshot(t, strings.Repeat("4", 64), func(s *Snapshot) { s.Tags = append(s.Tags[:4:4], "ubos-role:other") })
	if odd.isManifest() {
		t.Fatal("foreign role accepted as manifest")
	}
}
