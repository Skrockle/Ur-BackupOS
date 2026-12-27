package restic

import (
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/backuptags"
)

func agentCompletionSnapshot(id, hostname, path string, tags []string) Snapshot {
	return Snapshot{Time: time.Now().UTC(), ID: id, Tree: strings.Repeat("b", 64), Paths: []string{path}, Hostname: hostname, Tags: tags, ProgramVersion: "restic " + Version}
}

func TestAgentCompletionRequiresExactlyOneMatchingExecution(t *testing.T) {
	instance, policy, job, execution := strings.Repeat("a", 32), "daily", "job-1", strings.Repeat("c", 32)
	b := Binding{PolicyID: policy, SourceID: "source", SourcePath: "/srv/data"}
	tags, e := backuptags.New(instance, policy, job, execution)
	if e != nil {
		t.Fatal(e)
	}
	id := strings.Repeat("d", 64)
	digest := strings.Repeat("e", 64)
	verified, e := verifyAgentSnapshot(instance, b, job, execution, []Snapshot{agentCompletionSnapshot(id, "source", "/srv/data", tags)}, map[string]string{id: digest})
	if e != nil || verified.SnapshotID != id || verified.SnapshotDigest != digest {
		t.Fatal("verified execution rejected", e)
	}
	// Two snapshots for one execution are ambiguous and block.
	ambiguous := append([]Snapshot(nil), agentCompletionSnapshot(id, "source", "/srv/data", tags))
	ambiguous = append(ambiguous, agentCompletionSnapshot(strings.Repeat("f", 64), "source", "/srv/data", tags))
	if _, e = verifyAgentSnapshot(instance, b, job, execution, ambiguous, nil); e == nil {
		t.Fatal("ambiguous execution accepted")
	}
	// Zero matching snapshots never commit.
	if _, e = verifyAgentSnapshot(instance, b, job, execution, nil, nil); e == nil {
		t.Fatal("absent execution committed")
	}
	// A missing raw snapshot digest blocks the commit.
	if _, e = verifyAgentSnapshot(instance, b, job, execution, []Snapshot{agentCompletionSnapshot(id, "source", "/srv/data", tags)}, map[string]string{}); e == nil {
		t.Fatal("unverifiable snapshot digest accepted")
	}
}

func TestAgentCompletionRefusesForeignExecutions(t *testing.T) {
	instance, policy, job, execution := strings.Repeat("a", 32), "daily", "job-1", strings.Repeat("c", 32)
	b := Binding{PolicyID: policy, SourceID: "source", SourcePath: "/srv/data"}
	id := strings.Repeat("d", 64)
	raw := map[string]string{id: strings.Repeat("e", 64)}
	for name, change := range map[string]func() ([]Snapshot, string, string, string, Binding){
		"foreign execution": func() ([]Snapshot, string, string, string, Binding) {
			tags, e := backuptags.New(instance, policy, job, strings.Repeat("9", 32))
			if e != nil {
				t.Fatal(e)
			}
			return []Snapshot{agentCompletionSnapshot(id, "source", "/srv/data", tags)}, instance, job, execution, b
		},
		"foreign job": func() ([]Snapshot, string, string, string, Binding) {
			tags, e := backuptags.New(instance, policy, "other-job", execution)
			if e != nil {
				t.Fatal(e)
			}
			return []Snapshot{agentCompletionSnapshot(id, "source", "/srv/data", tags)}, instance, job, execution, b
		},
		"foreign policy": func() ([]Snapshot, string, string, string, Binding) {
			tags, e := backuptags.New(instance, "weekly", job, execution)
			if e != nil {
				t.Fatal(e)
			}
			return []Snapshot{agentCompletionSnapshot(id, "source", "/srv/data", tags)}, instance, job, execution, b
		},
		"foreign instance": func() ([]Snapshot, string, string, string, Binding) {
			tags, e := backuptags.New(strings.Repeat("8", 32), policy, job, execution)
			if e != nil {
				t.Fatal(e)
			}
			return []Snapshot{agentCompletionSnapshot(id, "source", "/srv/data", tags)}, instance, job, execution, b
		},
		"malformed tags": func() ([]Snapshot, string, string, string, Binding) {
			return []Snapshot{agentCompletionSnapshot(id, "source", "/srv/data", []string{"ubos-instance:" + instance})}, instance, job, execution, b
		},
	} {
		points, wantInstance, wantJob, wantExecution, wantBinding := change()
		if _, e := verifyAgentSnapshot(wantInstance, wantBinding, wantJob, wantExecution, points, raw); e == nil {
			t.Fatal(name, "adopted into a commit")
		}
	}
}

func TestAgentCompletionBindsHostnameAndPath(t *testing.T) {
	instance, policy, job, execution := strings.Repeat("a", 32), "daily", "job-1", strings.Repeat("c", 32)
	b := Binding{PolicyID: policy, SourceID: "source", SourcePath: "/srv/data"}
	tags, e := backuptags.New(instance, policy, job, execution)
	if e != nil {
		t.Fatal(e)
	}
	id := strings.Repeat("d", 64)
	raw := map[string]string{id: strings.Repeat("e", 64)}
	wrongHost := []Snapshot{agentCompletionSnapshot(id, "other-host", "/srv/data", tags)}
	if _, e = verifyAgentSnapshot(instance, b, job, execution, wrongHost, raw); e == nil {
		t.Fatal("foreign hostname adopted")
	}
	wrongPath := []Snapshot{agentCompletionSnapshot(id, "source", "/other/data", tags)}
	if _, e = verifyAgentSnapshot(instance, b, job, execution, wrongPath, raw); e == nil {
		t.Fatal("foreign path adopted")
	}
	// A foreign-policy snapshot in the same repository is never adopted, and the
	// matching execution is still verified beside it.
	foreignTags, e := backuptags.New(instance, "weekly", job, execution)
	if e != nil {
		t.Fatal(e)
	}
	points := []Snapshot{agentCompletionSnapshot(strings.Repeat("f", 64), "source", "/srv/data", foreignTags), agentCompletionSnapshot(id, "source", "/srv/data", tags)}
	verified, e := verifyAgentSnapshot(instance, b, job, execution, points, raw)
	if e != nil || verified.SnapshotID != id {
		t.Fatal("beside foreign snapshot rejected", e)
	}
}

// A computer that lost power leaves the lock of its interrupted run behind.
// Behind the repository gate that run is over: the lock must not hold up the
// backup that followed it.
func TestLockOfAnEarlierRunDoesNotHoldUpTheNextBackup(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	began := now.Add(-5 * time.Minute)
	for content, want := range map[string]bool{
		`{"time":"2026-12-27T11:54:59Z"}`:                    true,
		`{"time":"2026-12-27T11:55:00Z"}`:                    false, // the run itself
		`{"time":"2026-12-27T11:58:00Z"}`:                    false,
		`{"time":"2026-12-27T11:54:59Z","exclusive":true}`:   false,
		`{"time":"2026-12-27T11:54:59Z","exclusive":"nope"}`: false,
		`{}`: false,
	} {
		if staleLock([]byte(content), now, began) != want {
			t.Errorf("lock %q: stale must be %v", content, want)
		}
	}
	if staleLock([]byte(`{"time":"2026-12-27T11:54:59Z"}`), now, time.Time{}) {
		t.Error("without the gate only the age counts")
	}
}

func TestOnlyAnExpiredLockIsStale(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	for content, want := range map[string]bool{
		`{"time":"2026-12-27T11:30:00Z"}`: true,
		`{"time":"2026-12-27T11:30:01Z"}`: false,
		`{"time":"2026-12-27T13:00:00Z"}`: false,
		`{"exclusive":true}`:              false,
		`{"time":"yesterday"}`:            false,
		``:                                false,
	} {
		if staleLock([]byte(content), now, time.Time{}) != want {
			t.Errorf("lock %q: stale must be %v", content, want)
		}
	}
}
