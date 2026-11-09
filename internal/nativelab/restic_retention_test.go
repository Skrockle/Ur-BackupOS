//go:build linux && amd64

package nativelab

import (
	"context"
	"testing"
	"time"

	"ur-backupos/internal/archives"
	"ur-backupos/internal/jobs"
	"ur-backupos/internal/state"
)

// The adapter maps the verified native snapshot inventory into the retention
// computation: fresh snapshots fall inside the protection window, aged ones
// outside. The verdicts are a computation, never deletion permission.
func TestNativeRetentionCandidatesClassifyNativeSnapshots(t *testing.T) {
	f := newAdapterFixture(t, true)
	_, store, adapter := f.lab, f.store, f.adapter
	ctx := context.Background()
	if e := store.Enqueue(ctx, state.Job{ID: "retention-native", PolicyID: "lab-daily"}); e != nil {
		t.Fatal(e)
	}
	runner := jobs.Runner{Store: store, Adapter: adapter, Workers: 1, OperationTimeout: time.Hour, LeaseDuration: 2 * time.Second}
	running, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- runner.Run(running) }()
	awaitNativeJob(t, store, "retention-native", "succeeded")
	cancel()
	<-done
	if e := store.Enqueue(ctx, state.Job{ID: "retention-check", PolicyID: "lab-daily"}); e != nil {
		t.Fatal(e)
	}
	claim, e := store.ClaimNext(ctx, time.Now().UTC(), 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	verdicts, e := adapter.RetentionCandidates(ctx, claim, archives.RetentionPolicy{Window: 24 * time.Hour}, nil, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	if len(verdicts) != 1 {
		t.Fatalf("verdict count wrong: %+v", verdicts)
	}
	if !verdicts[0].Kept || verdicts[0].Reason != "window" {
		t.Fatalf("fresh snapshot must be kept by window: %+v", verdicts[0])
	}
	verdicts, e = adapter.RetentionCandidates(ctx, claim, archives.RetentionPolicy{Window: 24 * time.Hour}, nil, time.Now().UTC().Add(48*time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	if len(verdicts) != 1 || verdicts[0].Kept {
		t.Fatalf("aged snapshot must be deletable: %+v", verdicts)
	}
	if verdicts[0].DeleteAt.IsZero() {
		t.Fatal("deletable verdict must carry the earliest deletion time")
	}
}
