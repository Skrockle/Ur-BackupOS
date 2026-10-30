package sourceexec

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/sourceprofile"
)

func testPlan(t *testing.T) Plan {
	now := time.Now().UTC()
	return Plan{Format: 1, MaximumMillis: 60000, Profile: sourceprofile.Profile{Format: 1, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: filepath.Join(t.TempDir(), "source[one]"), Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}, ExcludePaths: []string{"cache"}}, Binding: agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}, Offer: agentwire.Offer{ProtocolVersion: 1, JobID: "job", ExecutionID: strings.Repeat("a", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Operation: "backup", LeaseUntil: now.Add(time.Minute)}}
}

func TestBoundedLauncherPlanAndLiteralArguments(t *testing.T) {
	p := testPlan(t)
	data, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := DecodePlan(data, time.Now()); e != nil {
		t.Fatal(e)
	}
	for _, edit := range []func(*Plan){func(p *Plan) { p.Format++ }, func(p *Plan) { p.MaximumMillis = 0 }, func(p *Plan) { p.MaximumMillis = int64((8 * 24 * time.Hour) / time.Millisecond) }, func(p *Plan) { p.Offer.PolicyID = "other" }, func(p *Plan) { p.Offer.ExecutionID = "invalid" }, func(p *Plan) { p.Profile.ExplicitLive = false }, func(p *Plan) { p.Profile.Paths = []string{"../outside"} }} {
		bad := p
		edit(&bad)
		raw, _ := json.Marshal(bad)
		if _, e := DecodePlan(raw, time.Now()); e == nil {
			t.Fatal("unsafe source plan accepted")
		}
	}
	for _, raw := range [][]byte{[]byte(`{"format":1,"format":1}`), append(data[:len(data)-1:len(data)-1], []byte(`,"extra":true}`)...), []byte(strings.Repeat(" ", MaxPlanBytes+1))} {
		if _, e := DecodePlan(raw, time.Now()); e == nil {
			t.Fatal("ambiguous or oversized source plan accepted")
		}
	}
	args := arguments(p)
	if args[len(args)-1] != p.Profile.Root {
		t.Fatal("whole-root selection became a procfs link")
	}
	found := false
	for i, arg := range args {
		if arg == "--exclude" && i+1 < len(args) && strings.Contains(args[i+1], `source\[one\]/cache`) {
			found = true
		}
	}
	if !found {
		t.Fatal("literal native exclusion was not escaped")
	}
}

func TestHeartbeatCannotSwitchExecutionRewindOrSkip(t *testing.T) {
	p := testPlan(t)
	h := Heartbeat{Format: 1, ExecutionID: p.Offer.ExecutionID, Sequence: 2, LeaseUntil: p.Offer.LeaseUntil.Add(time.Second)}
	data, _ := json.Marshal(h)
	if _, e := decodeHeartbeat(data, p, 1, p.Offer.LeaseUntil, time.Now()); e != nil {
		t.Fatal(e)
	}
	for _, edit := range []func(*Heartbeat){func(h *Heartbeat) { h.Format++ }, func(h *Heartbeat) { h.ExecutionID = strings.Repeat("b", 32) }, func(h *Heartbeat) { h.Sequence = 1 }, func(h *Heartbeat) { h.Sequence = 3 }, func(h *Heartbeat) { h.LeaseUntil = p.Offer.LeaseUntil.Add(-time.Second) }, func(h *Heartbeat) { h.LeaseUntil = time.Now().Add(11 * time.Minute) }} {
		bad := h
		edit(&bad)
		data, _ := json.Marshal(bad)
		if _, e := decodeHeartbeat(data, p, 1, p.Offer.LeaseUntil, time.Now()); e == nil {
			t.Fatal("unsafe heartbeat accepted")
		}
	}
}
