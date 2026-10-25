package monitoring

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

func fixture() Snapshot {
	now := time.Unix(1800000000, 0).UTC()
	return Snapshot{
		ObservedAt: now, Valid: true,
		Policies: []Policy{{ID: "p1", LastBackupSuccess: now.Add(-time.Hour), LastAgentSeen: now}},
		Targets: []Target{
			{ID: "t1", Kind: Local, Checks: []Check{{Kind: Structure}, {Kind: Content}}},
			{ID: "t2", Kind: USB, Checks: []Check{{Kind: Structure}, {Kind: Content}}},
			{ID: "t3", Kind: S3, Checks: []Check{{Kind: Structure}, {Kind: Content}}},
		},
		Points: []PointState{
			{PolicyID: "p1", TargetID: "t1", RPOTarget: time.Hour, RecoveryPoint: now.Add(-time.Hour)},
			{PolicyID: "p1", TargetID: "t2", RPOTarget: time.Hour, PendingPoints: 1, OldestPending: now.Add(-time.Hour)},
			{PolicyID: "p1", TargetID: "t3", RPOTarget: time.Hour},
		}, JobsRunning: 1, JobsFailed: 2,
	}
}

func TestStoreInitialAndNeverSuccessful(t *testing.T) {
	store := NewStore()
	if got := store.Snapshot(); got.Valid || !got.ObservedAt.IsZero() || len(got.Policies) != 0 {
		t.Fatalf("unexpected initial snapshot: %+v", got)
	}
	s := fixture()
	s.Policies[0].LastBackupSuccess = time.Time{}
	if err := store.Publish(s); err != nil {
		t.Fatal(err)
	}
	if got := store.Snapshot(); !reflect.DeepEqual(got, s) {
		t.Fatal("snapshot changed; never-successful must stay zero")
	}
}

func TestSnapshotRejectsInvalidAndDiscardsPreviousBusinessState(t *testing.T) {
	cases := map[string]func(*Snapshot){
		"explicit invalid":           func(s *Snapshot) { s.Valid = false },
		"missing observation":        func(s *Snapshot) { s.ObservedAt = time.Time{} },
		"negative observation":       func(s *Snapshot) { s.ObservedAt = time.Unix(-1, 0) },
		"empty id":                   func(s *Snapshot) { s.Policies[0].ID = "" },
		"long id":                    func(s *Snapshot) { s.Policies[0].ID = strings.Repeat("a", 65) },
		"sensitive id":               func(s *Snapshot) { s.Targets[0].ID = "/SECRET_MARKER" },
		"invalid first id character": func(s *Snapshot) { s.Policies[0].ID = "_p" },
		"uppercase id":               func(s *Snapshot) { s.Policies[0].ID = "P1" },
		"duplicate policy":           func(s *Snapshot) { s.Policies = append(s.Policies, s.Policies[0]) },
		"duplicate target":           func(s *Snapshot) { s.Targets = append(s.Targets, s.Targets[0]) },
		"duplicate pair":             func(s *Snapshot) { s.Points = append(s.Points, s.Points[0]) },
		"unknown policy":             func(s *Snapshot) { s.Points[0].PolicyID = "missing" },
		"unknown target":             func(s *Snapshot) { s.Points[0].TargetID = "missing" },
		"unknown target kind":        func(s *Snapshot) { s.Targets[0].Kind = "SECRET_MARKER" },
		"unknown check":              func(s *Snapshot) { s.Targets[0].Checks[0].Kind = "SECRET_MARKER" },
		"duplicate check":            func(s *Snapshot) { s.Targets[0].Checks[1].Kind = Structure },
		"missing check":              func(s *Snapshot) { s.Targets[0].Checks = s.Targets[0].Checks[:1] },
		"too many checks":            func(s *Snapshot) { s.Targets[0].Checks = append(s.Targets[0].Checks, Check{}) },
		"zero rpo":                   func(s *Snapshot) { s.Points[0].RPOTarget = 0 },
		"negative rpo":               func(s *Snapshot) { s.Points[0].RPOTarget = -time.Second },
		"pending without time":       func(s *Snapshot) { s.Points[1].OldestPending = time.Time{} },
		"pending time without count": func(s *Snapshot) { s.Points[1].PendingPoints = 0 },
		"local pending":              func(s *Snapshot) { s.Points[0].PendingPoints = 1; s.Points[0].OldestPending = s.ObservedAt },
		"local archive success":      func(s *Snapshot) { s.Points[0].LastArchiveSuccess = s.ObservedAt },
		"too many policies":          func(s *Snapshot) { s.Policies = make([]Policy, 257) },
		"too many targets":           func(s *Snapshot) { s.Targets = make([]Target, 257) },
		"too many pairs":             func(s *Snapshot) { s.Points = make([]PointState, 1025) },
	}
	// Every timestamp field is subject to the same validity boundary.
	for _, field := range []string{"backup", "agent", "check", "recovery", "archive", "pending", "restore"} {
		for _, mode := range []string{"future", "negative"} {
			cases[field+" "+mode] = func(s *Snapshot) {
				value := s.ObservedAt.Add(time.Second)
				if mode == "negative" {
					value = time.Unix(-1, 0)
				}
				switch field {
				case "backup":
					s.Policies[0].LastBackupSuccess = value
				case "agent":
					s.Policies[0].LastAgentSeen = value
				case "check":
					s.Targets[0].Checks[0].LastSuccess = value
				case "recovery":
					s.Points[0].RecoveryPoint = value
				case "archive":
					s.Points[1].LastArchiveSuccess = value
				case "pending":
					s.Points[1].OldestPending = value
				case "restore":
					s.Points[0].LastRestoreTest = value
				}
			}
		}
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			store := NewStore()
			good := fixture()
			if err := store.Publish(good); err != nil {
				t.Fatal(err)
			}
			bad := fixture()
			mutate(&bad)
			err := store.Publish(bad)
			if err == nil || strings.Contains(err.Error(), "SECRET_MARKER") {
				t.Fatalf("unsafe validation error: %v", err)
			}
			got := store.Snapshot()
			if got.Valid || !got.ObservedAt.Equal(good.ObservedAt) || len(got.Policies)+len(got.Targets)+len(got.Points) != 0 || got.JobsRunning+got.JobsFailed != 0 {
				t.Fatal("invalid update retained business data or refreshed time")
			}
		})
	}
}

func maximumFixture() Snapshot {
	s := Snapshot{ObservedAt: fixture().ObservedAt, Valid: true}
	for i := 0; i < 256; i++ {
		s.Policies = append(s.Policies, Policy{ID: fmt.Sprintf("p%d", i)})
		s.Targets = append(s.Targets, Target{ID: fmt.Sprintf("t%d", i), Kind: USB, Checks: []Check{{Kind: Structure}, {Kind: Content}}})
		for j := 0; j < 4; j++ {
			s.Points = append(s.Points, PointState{PolicyID: fmt.Sprintf("p%d", i), TargetID: fmt.Sprintf("t%d", (4*i+j)%256), RPOTarget: time.Hour})
		}
	}
	return s
}

func TestSnapshotLimitsAndCopies(t *testing.T) {
	store := NewStore()
	if err := store.Publish(maximumFixture()); err != nil {
		t.Fatal(err)
	}
	s := fixture()
	s.Policies[0].ID = strings.Repeat("a", 64)
	for i := range s.Points {
		s.Points[i].PolicyID = s.Policies[0].ID
	}
	if err := store.Publish(s); err != nil {
		t.Fatal(err)
	}
	expected := store.Snapshot()
	s.Policies[0].ID = "changed"
	s.Targets[0].Checks[0].Kind = "changed"
	s.Points[0].TargetID = "changed"
	got := store.Snapshot()
	got.Policies[0].ID = "changed"
	got.Targets[0].Checks[0].Kind = "changed"
	got.Points[0].TargetID = "changed"
	if !reflect.DeepEqual(expected, store.Snapshot()) {
		t.Fatal("store shares mutable slices")
	}
}

func TestConcurrentSnapshotsRemainIndependent(t *testing.T) {
	store := NewStore()
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Go(func() {
			for j := 0; j < 100; j++ {
				if err := store.Publish(fixture()); err != nil {
					t.Error(err)
				}
				s := store.Snapshot()
				if !s.Valid || len(s.Targets) != 3 {
					t.Error("inconsistent snapshot")
					return
				}
				s.Targets[0].Checks[0].Kind = "changed"
			}
		})
	}
	wg.Wait()
}

func TestPairIdentifiersAreBoundedBeforeReferenceResolution(t *testing.T) {
	for _, field := range []string{"policy", "target"} {
		s := fixture()
		oversized := strings.Repeat("x", 1<<20)
		if field == "policy" {
			s.Points[0].PolicyID = oversized
		} else {
			s.Points[0].TargetID = oversized
		}
		// Distinguish the syntax/size boundary from the later unknown-object
		// lookup: huge identifiers must never be passed to map hashing.
		err := validateSnapshot(s)
		if err == nil || err.Error() != "invalid snapshot pair identifier" {
			t.Fatalf("%s identifier reached reference resolution: %v", field, err)
		}
	}
}
