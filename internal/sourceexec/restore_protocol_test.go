//go:build linux && amd64

package sourceexec

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/repochannel"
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

// A network repository changes only the repository address: no endpoint,
// credential or CA path can reach the restore process through its plan.
func TestRestoreChannelChangesOnlyTheRepositoryAddress(t *testing.T) {
	local, channel := restoreTestPlan(), restoreTestPlan()
	channel.Channel = true
	raw, _ := json.Marshal(local)
	if strings.Contains(string(raw), "channel") {
		t.Fatal("local plan digest input changed")
	}
	want, got := restoreArguments(local), restoreArguments(channel)
	if len(want) != len(got) || want[2] != "/repository" || got[2] != "rest:http+unix:///repository/native.sock:/" {
		t.Fatal("unexpected repository address", got)
	}
	want[2] = got[2]
	if !reflect.DeepEqual(want, got) {
		t.Fatal("channel changed another argument", got)
	}
}

func channelRole(t *testing.T, objects map[string]string) inherited {
	t.Helper()
	dir := t.TempDir()
	if e := os.Chmod(dir, 0o700); e != nil {
		t.Fatal(e)
	}
	held, e := os.Open(dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { held.Close() })
	path := fmt.Sprintf("/proc/self/fd/%d/%s", held.Fd(), repochannel.Name)
	listener, e := net.Listen("unix", path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(path, 0o600); e != nil {
		t.Fatal(e)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, ok := objects[r.URL.Path]
		if !ok {
			w.WriteHeader(404)
			return
		}
		io.WriteString(w, data)
	})}
	done := make(chan struct{})
	go func() { server.Serve(listener); close(done) }()
	t.Cleanup(func() { server.Close(); <-done })
	var f inherited
	f.files[7] = held
	return f
}

func TestRestoreChannelBindsConfigurationAndSnapshot(t *testing.T) {
	digest := func(value string) string {
		sum := sha256.Sum256([]byte(value))
		return hex.EncodeToString(sum[:])
	}
	p := restoreTestPlan()
	p.Channel, p.NativeConfigSHA256, p.SnapshotID = true, digest("config"), digest("snapshot")
	snapshot := "/snapshots/" + p.SnapshotID
	if !restoreChannelMatches(p, channelRole(t, map[string]string{"/config": "config", snapshot: "snapshot"})) {
		t.Fatal("bound repository refused")
	}
	for name, objects := range map[string]map[string]string{
		"foreign configuration": {"/config": "other", snapshot: "snapshot"},
		"changed snapshot":      {"/config": "config", snapshot: "changed"},
		"missing snapshot":      {"/config": "config"},
		"oversized snapshot":    {"/config": "config", snapshot: strings.Repeat("x", 2<<20+1)},
	} {
		if restoreChannelMatches(p, channelRole(t, objects)) {
			t.Error("accepted", name)
		}
	}
	empty, e := os.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer empty.Close()
	var f inherited
	f.files[7] = empty
	if restoreChannelMatches(p, f) {
		t.Fatal("missing channel accepted")
	}
}

func restoreChannelMatches(p RestorePlan, f inherited) bool {
	return channelMatches(f, channelObject{"config", p.NativeConfigSHA256, 64 << 10}, channelObject{"snapshots/" + p.SnapshotID, p.SnapshotID, 2 << 20})
}
