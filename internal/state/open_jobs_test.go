package state

import (
	"context"
	"testing"
	"time"
)

func TestOpenJobsKnowTheirBeginUntilTheyEnd(t *testing.T) {
	s, _, first, _ := restoreRequestFixture(t)
	ctx, now := context.Background(), time.Now().UTC()
	_ = first
	before, err := s.OpenJobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{s.CreateSource(ctx, Source{ID: "pc", Kind: "linux"}), s.CreateTarget(ctx, Target{ID: "pc", Kind: "local"}), s.CreatePolicy(ctx, Policy{ID: "pc", SourceID: "pc", TargetID: "pc"}), s.Enqueue(ctx, Job{ID: "pc-1", PolicyID: "pc"})} {
		if err != nil {
			t.Fatal(err)
		}
	}
	find := func() (OpenJob, bool) {
		t.Helper()
		jobs, err := s.OpenJobs(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, j := range jobs {
			if j.ID == "pc-1" {
				return j, true
			}
		}
		return OpenJob{}, false
	}
	if j, ok := find(); !ok || j.State != "queued" || j.SourceID != "pc" || !j.Began.IsZero() {
		t.Fatal(j, ok, len(before))
	}
	c, err := s.ClaimNext(ctx, now, 8, time.Minute)
	if err != nil || c.ID != "pc-1" {
		t.Fatal(c.ID, err)
	}
	if j, _ := find(); j.State != "running" || !j.Began.Equal(now) {
		t.Fatal(j)
	}
	if err = s.Resolve(ctx, c, now, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Absent, Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	if j, ok := find(); ok && !j.Began.IsZero() {
		t.Fatal("begin of an attempt that ended", j)
	}
}
