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
	return Plan{Format: 1, MaximumMillis: 60000, Profile: sourceprofile.Profile{Format: 1, PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: filepath.Join(t.TempDir(), "source[one]"), Consistency: "live-files", ExplicitLive: true, Paths: []string{"."}, ExcludePaths: []string{"cache"}}, Binding: agentwire.Binding{SourceID: "source", RepositoryID: "repo", PolicyIDs: []string{"daily"}}, Offer: agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: "job", ExecutionID: strings.Repeat("a", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Operation: "backup", LeaseUntil: now.Add(time.Minute)}}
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

func TestChannelPlanNamesOnlyThePrivateSocket(t *testing.T) {
	p := testPlan(t)
	p.Instance = strings.Repeat("b", 32)
	p.ChannelConfigSHA256 = strings.Repeat("c", 64)
	raw, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = DecodePlan(raw, time.Now()); e != nil {
		t.Fatal(e)
	}
	for _, args := range [][]string{arguments(p), manifestArguments(p)} {
		if args[1] != "--repo" || args[2] != "rest:http+unix:///proc/self/fd/7/native.sock:/" {
			t.Fatal("channel plan names another repository", args[2])
		}
	}
	for _, digest := range []string{"c", strings.Repeat("C", 64), strings.Repeat("c", 63) + "/"} {
		p.ChannelConfigSHA256 = digest
		raw, _ = json.Marshal(p)
		if _, e = DecodePlan(raw, time.Now()); e == nil {
			t.Fatal("invalid channel digest accepted", digest)
		}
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

func TestLauncherStartWindowExpiresOnlyBeforeNativeStart(t *testing.T) {
	p := testPlan(t)
	now := time.Now()
	for _, deadline := range []time.Time{now, now.Add(-time.Nanosecond), time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2200, 1, 1, 0, 0, 0, 0, time.UTC)} {
		p.StartBefore = deadline
		p.Offer.StartBefore = deadline
		data, _ := json.Marshal(p)
		if _, err := DecodePlan(data, now); err == nil {
			t.Fatal("expired or unsupported launch deadline accepted")
		}
	}
	p.StartBefore = now.Add(time.Second)
	p.Offer.StartBefore = p.StartBefore
	data, _ := json.Marshal(p)
	if _, err := DecodePlan(data, now); err != nil {
		t.Fatal(err)
	}
	cutoff := startCutoff(p, now)
	if !startPermitted(p, cutoff, now.Add(time.Second-time.Nanosecond)) {
		t.Fatal("open window rejected")
	}
	if startPermitted(p, cutoff, now.Add(time.Second)) {
		t.Fatal("window equality accepted")
	}
	// A backwards wall clock must not extend the already captured local cutoff.
	if startPermitted(p, cutoff, now.Add(2*time.Second)) {
		t.Fatal("local cutoff extended")
	}
	p.StartBefore = time.Time{}
	p.Offer.StartBefore = time.Time{}
	if !startPermitted(p, startCutoff(p, now), now.Add(24*time.Hour)) {
		t.Fatal("unpooled job acquired an implicit start window")
	}
}

func TestLauncherStartWindowMustMatchBoundOffer(t *testing.T) {
	p := testPlan(t)
	p.Offer.StartBefore = time.Now().Add(time.Minute)
	for _, deadline := range []time.Time{time.Time{}, p.Offer.StartBefore.Add(time.Second), p.Offer.StartBefore.Add(-time.Second)} {
		p.StartBefore = deadline
		raw, _ := json.Marshal(p)
		if _, err := DecodePlan(raw, time.Now()); err == nil {
			t.Fatal("launcher changed or removed bound offer deadline")
		}
	}
	p.StartBefore = p.Offer.StartBefore
	raw, _ := json.Marshal(p)
	if _, err := DecodePlan(raw, time.Now()); err != nil {
		t.Fatal(err)
	}
}

func TestControllerSnapshotAttributionIsTyped(t *testing.T) {
	p := testPlan(t)
	p.Instance = strings.Repeat("b", 32)
	raw, _ := json.Marshal(p)
	if _, err := DecodePlan(raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	args := arguments(p)
	found := map[string]bool{}
	for i, arg := range args {
		if arg == "--tag" && i+1 < len(args) {
			found[args[i+1]] = true
		}
	}
	if len(found) != 4 || !found["ubos-instance:"+p.Instance] || !found["ubos-job:"+p.Offer.JobID] || !found["ubos-policy:"+p.Offer.PolicyID] || !found["ubos-execution:"+p.Offer.ExecutionID] {
		t.Fatal("controller attribution differs")
	}
	p.Instance = "../foreign"
	raw, _ = json.Marshal(p)
	if _, err := DecodePlan(raw, time.Now()); err == nil {
		t.Fatal("free instance accepted")
	}
}

func TestManifestPlanRequiresAttributionAndBacksUpOnlyTheManifest(t *testing.T) {
	p := testPlan(t)
	if manifestReady(p) {
		t.Fatal("manifest plan without instance and native identity accepted")
	}
	p.Instance = strings.Repeat("9", 32)
	if manifestReady(p) {
		t.Fatal("manifest plan without native repository identity accepted")
	}
	p.NativeRepositoryID = strings.Repeat("7", 64)
	if !manifestReady(p) {
		t.Fatal("complete manifest plan refused")
	}
	data, _ := json.Marshal(p)
	if _, e := DecodePlan(data, time.Now()); e != nil {
		t.Fatal(e)
	}
	for _, value := range []string{"7", strings.Repeat("G", 64), strings.Repeat("A", 64), strings.Repeat("7", 66)} {
		bad := p
		bad.NativeRepositoryID = value
		raw, _ := json.Marshal(bad)
		if _, e := DecodePlan(raw, time.Now()); e == nil {
			t.Fatal("non-canonical native repository identity accepted", value)
		}
	}
	if ManifestName(p) != "source-manifest-"+p.Offer.ExecutionID {
		t.Fatal("unexpected manifest name")
	}
	args := manifestArguments(p)
	if args[len(args)-2] != "--" || args[len(args)-1] != ManifestName(p) {
		t.Fatal("manifest run backs up more than its manifest", args)
	}
	var tags []string
	for i, arg := range args {
		if arg == "--tag" {
			tags = append(tags, args[i+1])
		}
		if arg == "--exclude" || strings.Contains(arg, p.Profile.Root) {
			t.Fatal("manifest run names the source", args)
		}
	}
	want := []string{"ubos-instance:" + p.Instance, "ubos-policy:daily", "ubos-job:job", "ubos-execution:" + p.Offer.ExecutionID, "ubos-role:manifest"}
	if strings.Join(tags, ",") != strings.Join(want, ",") {
		t.Fatal("manifest attribution differs", tags)
	}
	b := manifestBinding(p)
	if b.Instance != p.Instance || b.NativeRepositoryID != p.NativeRepositoryID || b.SourceID != "source" || b.RepositoryID != "repo" || b.ExecutionID != p.Offer.ExecutionID || b.JobID != "job" || b.PolicyID != "daily" {
		t.Fatal("manifest header not derived from the plan", b)
	}
}
