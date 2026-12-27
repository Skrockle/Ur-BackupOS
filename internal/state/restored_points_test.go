package state

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestRestoredPointsNamesThePointOnlyAfterTheRestoreSucceeded(t *testing.T) {
	s, _, c := reconcilingRestore(t)
	ctx := context.Background()
	if points, err := s.RestoredPoints(ctx); err != nil || len(points) != 0 {
		t.Fatal("open restore counted", points, err)
	}
	later := time.Now().UTC().Add(2 * time.Minute)
	c, err := s.ClaimNext(ctx, later, 1, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Resolve(ctx, c, later, Outcome{JobID: c.ID, ExecutionID: c.ExecutionID, Status: Committed, Reference: strings.Repeat("a", 64), Quiescent: true}); err != nil {
		t.Fatal(err)
	}
	points, err := s.RestoredPoints(ctx)
	if err != nil || len(points) != 1 || points[c.ID] {
		t.Fatal(points, err)
	}
	for id := range points {
		if jobByID(t, s, id).Kind != "backup" {
			t.Fatal("not a backup point", id)
		}
	}
}
