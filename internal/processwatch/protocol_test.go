package processwatch

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestHeartbeatRetainsExecutionSequenceAndBoundedLease(t *testing.T) {
	now := time.Now().UTC()
	execution := strings.Repeat("a", 32)
	lease := now.Add(time.Minute)
	good := Heartbeat{1, execution, 1, lease}
	data, _ := json.Marshal(good)
	if _, err := DecodeHeartbeat(data, execution, 0, lease, now); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Heartbeat){func(h *Heartbeat) { h.ExecutionID = strings.Repeat("b", 32) }, func(h *Heartbeat) { h.Sequence = 2 }, func(h *Heartbeat) { h.LeaseUntil = lease.Add(-time.Second) }, func(h *Heartbeat) { h.LeaseUntil = now.Add(11 * time.Minute) }} {
		bad := good
		mutate(&bad)
		raw, _ := json.Marshal(bad)
		if _, err := DecodeHeartbeat(raw, execution, 0, lease, now); err == nil {
			t.Fatal("invalid heartbeat accepted")
		}
	}
	if _, err := DecodeHeartbeat(data, execution, 604800, lease, now); err == nil {
		t.Fatal("unbounded heartbeat sequence")
	}
	if _, err := DecodeHeartbeat(data, execution, 0, lease, lease); err == nil {
		t.Fatal("expired lease accepted")
	}
}

func TestFrameReaderEnforcesExactBound(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	go func() { w.Write([]byte(strings.Repeat("x", 33) + "\n")); w.Close() }()
	frame := <-Frames(context.Background(), r, 32)
	if frame.Err == nil {
		t.Fatal("oversized frame delivered as valid data")
	}
}

func TestInvalidLimitsNeverStartChild(t *testing.T) {
	now := time.Now()
	good := Limits{ExecutionID: strings.Repeat("a", 32), Started: now, LeaseUntil: now.Add(time.Minute), MaximumMillis: 1000}
	for _, mutate := range []func(*Limits){func(l *Limits) { l.ExecutionID = "invalid" }, func(l *Limits) { l.MaximumMillis = 0 }, func(l *Limits) { l.Started = now.Add(time.Hour) }, func(l *Limits) { l.LeaseUntil = now.Add(time.Hour) }} {
		bad := good
		mutate(&bad)
		worker := &exec.Cmd{Path: "/unused-invalid-limit-command"}
		called := false
		receipt := Run(context.Background(), worker, func() {}, make(chan Frame), bad, func() { called = true })
		if receipt.Started || !receipt.Quiescent || worker.Process != nil || called {
			t.Fatal("invalid limits reached child", receipt)
		}
	}
}

func TestUnqualifiedCommandIsRejectedBeforeNativeStart(t *testing.T) {
	now := time.Now()
	worker := &exec.Cmd{Path: "/unused-unqualified-command"}
	receipt := Run(context.Background(), worker, func() {}, make(chan Frame), Limits{ExecutionID: strings.Repeat("a", 32), Started: now, LeaseUntil: now.Add(time.Minute), MaximumMillis: 1000}, nil)
	if receipt.Started || !receipt.Quiescent {
		t.Fatal("unqualified process group reached native start", receipt)
	}
}
