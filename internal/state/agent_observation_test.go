package state

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
)

func TestAgentObservationsAreBoundMonotonicAndNeverCompleteJobs(t *testing.T) {
	s, dir := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 110, now)
	token, e := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.EnrollIdentity(ctx, token, cert, now); e != nil {
		t.Fatal(e)
	}
	c, e := s.ClaimNext(ctx, now, 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	report := agentwire.Status{ProtocolVersion: 1, JobID: c.ID, ExecutionID: c.ExecutionID, Sequence: 1, Phase: "uploading", FilesObserved: 2, BytesObserved: 200}
	record := func(v agentwire.Status) error {
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return s.RecordAgentStatus(ctx, cert.Fingerprint(), b, now)
	}
	if record(report) == nil {
		t.Fatal("unbound observation recorded")
	}
	if e = s.BindAgentDispatch(ctx, c, "agent-1", now); e != nil {
		t.Fatal(e)
	}
	encoded, _ := json.Marshal(report)
	attempts := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { attempts <- s.RecordAgentStatus(ctx, cert.Fingerprint(), encoded, now) }()
	}
	for i := 0; i < 2; i++ {
		if e := <-attempts; e != nil {
			t.Fatal("concurrent identical retry failed", e)
		}
	}
	if e = record(report); e != nil {
		t.Fatal(e)
	}
	if e = record(report); e != nil {
		t.Fatal("identical retry not idempotent", e)
	}
	conflict := report
	conflict.BytesObserved++
	if record(conflict) == nil {
		t.Fatal("conflicting same sequence accepted")
	}
	next := report
	next.Sequence = 3
	next.BytesObserved = 300
	if e = record(next); e != nil {
		t.Fatal(e)
	}
	if record(report) == nil {
		t.Fatal("old sequence replay accepted")
	}
	regression := next
	regression.Sequence++
	regression.BytesObserved = 100
	if record(regression) == nil {
		t.Fatal("counter regressed")
	}
	next.Sequence++
	next.Phase = "awaiting_reconciliation"
	if e = record(next); e != nil {
		t.Fatal(e)
	}
	terminal := next
	terminal.Sequence++
	terminal.Phase = "uploading"
	if record(terminal) == nil {
		t.Fatal("terminal observation restarted progress")
	}
	inventory, e := s.Inventory(ctx)
	if e != nil || inventory[0].State != "running" || inventory[0].Reference != "" || !inventory[0].LeaseUntil.Equal(c.LeaseUntil) {
		t.Fatal("agent progress changed execution ownership/outcome", e)
	}
	if e = validateDispatches(ctx, s.db); e != nil {
		t.Fatal("persisted observation failed integrity", e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	reopened, e := Open(ctx, dir)
	if e != nil {
		t.Fatal("valid dispatch did not survive restart", e)
	}
	defer reopened.Close()
	var saved int64
	if e = reopened.db.QueryRow("SELECT last_sequence FROM agent_dispatches WHERE execution_id=?", c.ExecutionID).Scan(&saved); e != nil || saved != 4 {
		t.Fatal("sequence not durable", e)
	}
	encoded, _ = json.Marshal(next)
	if reopened.RecordAgentStatus(ctx, cert.Fingerprint(), encoded, now) == nil {
		t.Fatal("restart revived old dispatch")
	}
	if _, e = reopened.db.Exec("UPDATE agent_dispatches SET observation_hash=?", strings.Repeat("0", 64)); e != nil {
		t.Fatal(e)
	}
	if e = reopened.Close(); e != nil {
		t.Fatal(e)
	}
	if corrupt, e := Open(ctx, dir); e == nil {
		corrupt.Close()
		t.Fatal("tampered observation hash accepted")
	}
}

func TestAgentProgressCannotOverwriteCorruptedPreviousReceipt(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 120, now)
	token, e := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.EnrollIdentity(ctx, token, cert, now); e != nil {
		t.Fatal(e)
	}
	c, e := s.ClaimNext(ctx, now, 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.BindAgentDispatch(ctx, c, "agent-1", now); e != nil {
		t.Fatal(e)
	}
	report := agentwire.Status{ProtocolVersion: 1, JobID: c.ID, ExecutionID: c.ExecutionID, Sequence: 1, Phase: "scanning"}
	data, _ := json.Marshal(report)
	if e = s.RecordAgentStatus(ctx, cert.Fingerprint(), data, now); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE agent_dispatches SET observation_hash=?", strings.Repeat("0", 64)); e != nil {
		t.Fatal(e)
	}
	report.Sequence++
	report.Phase = "uploading"
	data, _ = json.Marshal(report)
	if s.RecordAgentStatus(ctx, cert.Fingerprint(), data, now) == nil {
		t.Fatal("new status silently repaired corrupted prior receipt")
	}
}

func TestEndedObservationAdmitsOnlyFailedCorrections(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 401, now)
	token, e := s.InviteIdentity(ctx, agentPrincipal(), cert, now)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.EnrollIdentity(ctx, token, cert, now); e != nil {
		t.Fatal(e)
	}
	c, e := s.ClaimNext(ctx, now, 1, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.BindAgentDispatch(ctx, c, "agent-1", now); e != nil {
		t.Fatal(e)
	}
	record := func(sequence uint64, phase, errorCode string) error {
		v := agentwire.Status{ProtocolVersion: 1, JobID: c.ID, ExecutionID: c.ExecutionID, Sequence: sequence, Phase: phase, ErrorCode: errorCode}
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		return s.RecordAgentStatus(ctx, cert.Fingerprint(), b, now)
	}
	if e = record(1, "uploading", ""); e != nil {
		t.Fatal(e)
	}
	if e = record(2, "ended", ""); e != nil {
		t.Fatal("terminal ended observation rejected", e)
	}
	if e = record(3, "uploading", ""); e == nil {
		t.Fatal("progress after ended accepted")
	}
	if e = record(3, "ended", ""); e == nil {
		t.Fatal("second ended accepted")
	}
	if e = record(3, "failed", "native_failure"); e != nil {
		t.Fatal("late failed correction after ended rejected", e)
	}
}
