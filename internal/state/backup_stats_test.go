package state

import (
	"context"
	"math"
	"testing"
	"time"
)

// The values of a backup are shown, never judged: whatever they say, the
// outcome is the same.
func TestBackupStatsNeverChangeTheOutcome(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	good := BackupStats{StartedAt: now.Unix() - 840, EndedAt: now.Unix(), TotalBytes: 1 << 50, AddedBytes: 0, Files: 7}
	change := func(f func(*BackupStats)) *BackupStats { b := good; f(&b); return &b }
	for name, c := range map[string]struct {
		stats *BackupStats
		kept  bool
	}{
		"measured":         {&good, true},
		"instant":          {change(func(b *BackupStats) { b.StartedAt = b.EndedAt }), true},
		"empty source":     {change(func(b *BackupStats) { b.TotalBytes, b.Files = 0, 0 }), true},
		"missing":          {nil, false},
		"zero":             {&BackupStats{}, false},
		"end before start": {change(func(b *BackupStats) { b.EndedAt = b.StartedAt - 1 }), false},
		"negative size":    {change(func(b *BackupStats) { b.TotalBytes = -1 }), false},
		"negative added":   {change(func(b *BackupStats) { b.AddedBytes = math.MinInt64 }), false},
		"negative files":   {change(func(b *BackupStats) { b.Files = -1 }), false},
		"no real time":     {change(func(b *BackupStats) { b.StartedAt = 5 }), false},
		"far future":       {change(func(b *BackupStats) { b.EndedAt = math.MaxInt64 }), false},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := testStore(t)
			seed(t, s)
			ctx := context.Background()
			if err := s.Enqueue(ctx, Job{ID: "job-1", PolicyID: "daily"}); err != nil {
				t.Fatal(err)
			}
			claim := mustClaim(t, s, now)
			outcome := Outcome{JobID: claim.ID, ExecutionID: claim.ExecutionID, Status: Committed, Reference: "point-1", Quiescent: true, Stats: c.stats}
			if err := s.Resolve(ctx, claim, now, outcome); err != nil {
				t.Fatal(err)
			}
			snapshot, err := s.Snapshot(ctx)
			if err != nil || snapshot.Jobs[0].State != "succeeded" || snapshot.Jobs[0].FinishedAt != now.Unix() {
				t.Fatalf("outcome changed: %+v %v", snapshot.Jobs, err)
			}
			if got := snapshot.Jobs[0].Stats; got.Known() != c.kept || c.kept && got != *c.stats || !c.kept && got != (BackupStats{}) {
				t.Fatalf("got %+v", got)
			}
			if err = validateVersion(ctx, s.db, schemaVersion); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Only a succeeded backup has values: not an unconfirmed or failed attempt.
func TestBackupStatsOnlyForSucceededBackups(t *testing.T) {
	s, _ := testStore(t)
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	stats := &BackupStats{StartedAt: now.Unix() - 60, EndedAt: now.Unix(), TotalBytes: 10, AddedBytes: 5, Files: 1}
	if err := s.Enqueue(ctx, Job{ID: "job-1", PolicyID: "daily"}); err != nil {
		t.Fatal(err)
	}
	for _, o := range []Outcome{{Status: Unknown}, {Status: Absent, Quiescent: true}} {
		c := mustClaim(t, s, now)
		o.JobID, o.ExecutionID, o.Stats = c.ID, c.ExecutionID, stats
		if err := s.Resolve(ctx, c, now, o); err != nil {
			t.Fatal(err)
		}
		snapshot, err := s.Snapshot(ctx)
		if err != nil || snapshot.Jobs[0].Stats.Known() {
			t.Fatalf("%s: %+v %v", o.Status, snapshot.Jobs, err)
		}
		now = now.Add(time.Minute)
	}
}
