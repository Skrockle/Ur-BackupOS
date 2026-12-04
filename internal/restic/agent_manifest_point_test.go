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

func TestManifestCompanionsFollowOnlyForgottenExecutions(t *testing.T) {
	instance := strings.Repeat("9", 32)
	dataFor := func(id, execution string) Snapshot {
		tags, err := backuptags.New(instance, "daily", "job", execution)
		if err != nil {
			t.Fatal(err)
		}
		return Snapshot{ID: id, Tags: tags}
	}
	manifestFor := func(id, execution string) Snapshot {
		tags, err := backuptags.NewManifest(instance, "daily", "job", execution)
		if err != nil {
			t.Fatal(err)
		}
		return Snapshot{ID: id, Tags: tags}
	}
	e1, e2, e3 := strings.Repeat("1", 32), strings.Repeat("2", 32), strings.Repeat("3", 32)
	points := []Snapshot{dataFor("d1", e1), dataFor("d2", e2)}
	manifests := []Snapshot{manifestFor("m1", e1), manifestFor("m2", e2), manifestFor("orphan", e3)}
	got := manifestCompanions([]string{"d1"}, points, manifests)
	if len(got) != 1 || got[0] != "m1" {
		t.Fatal("forgotten point did not take exactly its manifest", got)
	}
	if got := manifestCompanions(nil, points, manifests); len(got) != 0 {
		t.Fatal("manifests selected without a forgotten point", got)
	}
	if got := manifestCompanions([]string{"d1", "d2"}, points, manifests); len(got) != 2 || got[0] != "m1" || got[1] != "m2" {
		t.Fatal("two forgotten points did not take both manifests", got)
	}
}

// An orphan manifest of an earlier failed execution stays inert: it neither
// blocks nor replaces the manifest of the execution that is being verified.
func TestFindManifestPointIgnoresOrphanOfEarlierExecution(t *testing.T) {
	b := Binding{PolicyID: "daily", SourceID: "source"}
	instance, execution := strings.Repeat("9", 32), strings.Repeat("a", 32)
	first, orphan := strings.Repeat("2", 64), strings.Repeat("3", 64)
	raw := map[string]string{first: strings.Repeat("e", 64), orphan: strings.Repeat("f", 64)}
	old := manifestSnapshot(t, orphan, func(s *Snapshot) {
		s.Tags, _ = backuptags.NewManifest(instance, "daily", "job", strings.Repeat("b", 32))
		s.Paths = []string{"/runtime/source-manifest-" + strings.Repeat("b", 32)}
	})
	got, _, err := findManifestPoint(instance, b, "job", execution, []Snapshot{old, manifestSnapshot(t, first, nil)}, raw)
	if err != nil || got.SnapshotID != first {
		t.Fatal("orphan manifest of an earlier execution disturbed the verification", err)
	}
	if ids := manifestCompanions(nil, nil, []Snapshot{old}); len(ids) != 0 {
		t.Fatal("orphan manifest selected for forget without a forgotten data point", ids)
	}
}
