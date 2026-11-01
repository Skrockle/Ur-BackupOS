//go:build linux && amd64

package sourceexec

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
)

func restoreTestPlan() RestorePlan {
	return RestorePlan{Format: 1, Instance: strings.Repeat("a", 32), Offer: agentwire.Offer{ProtocolVersion: agentwire.OfferVersion, JobID: "restore-job", ExecutionID: strings.Repeat("b", 32), PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Operation: "restore", LeaseUntil: time.Now().UTC().Add(time.Minute)}, DestinationID: "target", DestinationDigest: strings.Repeat("c", 64), TargetIdentity: strings.Repeat("d", 64), IntentDigest: strings.Repeat("e", 64), NativeConfigSHA256: strings.Repeat("f", 64), SnapshotID: strings.Repeat("1", 64), SnapshotDigest: strings.Repeat("2", 64), SourceRoot: "/missing-original/source", Paths: []string{"."}, MaximumMillis: 60000}
}
func TestPrivateRestorePlanBindsModePointTargetAndStartWindow(t *testing.T) {
	p := restoreTestPlan()
	data, _ := json.Marshal(p)
	if _, err := DecodeRestorePlan(data, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := DecodePlan(data, time.Now()); err == nil {
		t.Fatal("restore plan accepted as backup")
	}
	for _, mutate := range []func(*RestorePlan){func(p *RestorePlan) { p.Offer.Operation = "backup" }, func(p *RestorePlan) { p.SnapshotID = "latest" }, func(p *RestorePlan) { p.TargetIdentity = "untrusted" }, func(p *RestorePlan) { p.SourceRoot = "../escape" }, func(p *RestorePlan) { p.Paths = []string{"partial"} }, func(p *RestorePlan) { p.Offer.LeaseUntil = time.Now().Add(-time.Second) }, func(p *RestorePlan) { p.Offer.StartBefore = time.Now().Add(-time.Second) }} {
		bad := p
		mutate(&bad)
		raw, _ := json.Marshal(bad)
		if _, err := DecodeRestorePlan(raw, time.Now()); err == nil {
			t.Fatal("invalid restore plan accepted")
		}
	}
	var raw map[string]json.RawMessage
	json.Unmarshal(data, &raw)
	var offer map[string]json.RawMessage
	json.Unmarshal(raw["offer"], &offer)
	delete(offer, "start_before")
	raw["offer"], _ = json.Marshal(offer)
	missing, _ := json.Marshal(raw)
	if _, err := DecodeRestorePlan(missing, time.Now()); err == nil {
		t.Fatal("missing explicit start binding accepted")
	}
	args := restoreArguments(p)
	if args[len(args)-1] != "never" {
		t.Fatal("overwrite guard missing")
	}
	found := false
	for _, arg := range args {
		if arg == p.SnapshotID+":"+p.SourceRoot {
			found = true
		}
	}
	if !found {
		t.Fatal("point selection changed")
	}
}

func TestRestoreFeedConfirmsCurrentObservationBeforePlanEmission(t *testing.T) {
	p := restoreTestPlan()
	for _, mode := range []string{"missing", "foreign", "expired"} {
		writer := &recordedControl{}
		err := FeedRestore(context.Background(), writer, p, func() (agentwire.Offer, error) {
			current := p.Offer
			switch mode {
			case "missing":
				return agentwire.Offer{}, ErrPlan
			case "foreign":
				current.ExecutionID = strings.Repeat("f", 32)
			case "expired":
				current.LeaseUntil = time.Now().Add(-time.Second)
			}
			return current, nil
		})
		if err == nil || writer.buffer.Len() != 0 || !writer.closed {
			t.Fatal("unqualified observation emitted restore metadata", mode)
		}
	}
}

func TestPrivateRestoreFormatTwoKeepsLiteralSelectionAndLegacyBoundary(t *testing.T) {
	p := restoreTestPlan()
	p.Format = 2
	p.Paths = []string{"!file[1]*?", "parent/child"}
	raw, _ := json.Marshal(p)
	if _, err := DecodeRestorePlan(raw, time.Now()); err != nil {
		t.Fatal(err)
	}
	base := restoreTestPlan()
	want := append(restoreArguments(base), "--include", `/!file\[1\]\*\?`, "--include", "/parent/child")
	if !reflect.DeepEqual(restoreArguments(p), want) {
		t.Fatal("private native command or literal selection changed", restoreArguments(p))
	}
	for _, paths := range [][]string{nil, {}, {"../escape"}, {"/host"}, {"file\\name"}, {"parent", "parent/child"}, {"same", "same"}, {"z", "a"}, {".", "child"}, {"line\nname"}} {
		bad := p
		bad.Paths = paths
		data, _ := json.Marshal(bad)
		if _, err := DecodeRestorePlan(data, time.Now()); err == nil {
			t.Fatal("noncanonical v2 selection accepted", paths)
		}
	}
	for _, version := range []int{0, 1, 3} {
		bad := p
		bad.Format = version
		data, _ := json.Marshal(bad)
		if _, err := DecodeRestorePlan(data, time.Now()); err == nil {
			t.Fatal("legacy/unknown format accepted partial selection")
		}
	}
	p.Paths = []string{"."}
	data, _ := json.Marshal(p)
	if _, err := DecodeRestorePlan(data, time.Now()); err != nil || !reflect.DeepEqual(restoreArguments(p), restoreArguments(base)) {
		t.Fatal("v2 whole-root command changed", err)
	}
}
