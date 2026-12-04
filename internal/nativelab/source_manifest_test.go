//go:build linux && amd64

package nativelab

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/agentclient"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/sourceexec"
	"ur-backupos/internal/sourcemanifest"
)

// manifestPlan attributes the fixture plan for the manifest mode: a synthetic
// instance and the actual native repository identity of the fixture.
func manifestPlan(t *testing.T, f launcherFixture) sourceexec.Plan {
	t.Helper()
	var config struct {
		ID string `json:"id"`
	}
	if e := json.Unmarshal(f.l.run(t, 0, "cat", "config"), &config); e != nil || len(config.ID) != 64 {
		t.Fatal("native repository identity unavailable")
	}
	p := f.plan
	p.Instance = strings.Repeat("9", 32)
	p.NativeRepositoryID = config.ID
	return p
}

// runLauncherMode runs one actual launcher mode with the given plan under the
// live metadata watchdog and returns the captured output and exit code.
func runLauncherMode(t *testing.T, f launcherFixture, client *agentclient.Client, plan sourceexec.Plan, mode string) (*invocation, int) {
	t.Helper()
	watch, e := client.Watch(context.Background(), plan.Offer, 30*time.Second)
	if e != nil {
		t.Fatal(e)
	}
	defer watch.Close()
	c, writer, done := f.command(t, func(cmd *exec.Cmd) { cmd.Args[1] = mode })
	feedCtx, cancelFeed := context.WithCancel(watch.Context())
	defer cancelFeed()
	feedDone := make(chan error, 1)
	go func() { feedDone <- sourceexec.Feed(feedCtx, writer, plan, watch.CurrentOffer) }()
	var code int
	select {
	case e := <-done:
		done <- e
		code = exitCode(e)
	case <-time.After(30 * time.Second):
		t.Fatal("source launcher did not terminate")
	}
	cancelFeed()
	<-feedDone
	return c, code
}

// labPoints lists every snapshot of the fixture repository without the
// generic lab helper's fixed host assumption.
func labPoints(t *testing.T, f launcherFixture) []snapshot {
	t.Helper()
	var out []snapshot
	if e := json.Unmarshal(f.l.run(t, 0, "snapshots"), &out); e != nil {
		t.Fatal("native inventory rejected")
	}
	for _, s := range out {
		if !nativeID(s.ID) || !nativeID(s.Tree) {
			t.Fatal("invalid native snapshot identity")
		}
	}
	return out
}

func exitCode(e error) int {
	if e == nil {
		return 0
	}
	if exit, ok := e.(*exec.ExitError); ok {
		return exit.ExitCode()
	}
	return -1
}

// expectedSelection derives the expectation with the same builder from the
// test's own view of the source, independent of the launcher run.
func expectedSelection(t *testing.T, plan sourceexec.Plan) []sourcemanifest.Entry {
	t.Helper()
	root, e := os.OpenRoot(plan.Profile.Root)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	entries, e := sourcemanifest.BuildSelection(root.FS(), plan.Profile.Paths, plan.Profile.ExcludePaths)
	if e != nil {
		t.Fatal(e)
	}
	return entries
}

// manifestPoint finds the single manifest snapshot of the plan's execution and
// reads it back with the strict manifest reader.
func manifestPoint(t *testing.T, f launcherFixture, plan sourceexec.Plan) (snapshot, sourcemanifest.Binding, []sourcemanifest.Entry) {
	t.Helper()
	want, e := backuptags.NewManifest(plan.Instance, plan.Offer.PolicyID, plan.Offer.JobID, plan.Offer.ExecutionID)
	if e != nil {
		t.Fatal(e)
	}
	var found []snapshot
	for _, point := range labPoints(t, f) {
		for _, tag := range point.Tags {
			if tag == backuptags.ManifestRole {
				found = append(found, point)
			}
		}
	}
	if len(found) != 1 {
		t.Fatal("expected exactly one manifest snapshot", len(found))
	}
	point := found[0]
	if !reflect.DeepEqual(point.Tags, want) || point.Hostname != plan.Profile.SourceID || len(point.Paths) != 1 || filepath.Base(point.Paths[0]) != sourceexec.ManifestName(plan) {
		t.Fatal("manifest snapshot attribution differs", point.Tags, point.Paths)
	}
	// The engine stores a single backed-up file as the only root node.
	var nodes int
	scanner := bufio.NewScanner(bytes.NewReader(f.l.run(t, 0, "ls", point.ID)))
	for scanner.Scan() {
		var node struct {
			StructType string `json:"struct_type"`
			Type       string `json:"type"`
			Path       string `json:"path"`
		}
		if json.Unmarshal(scanner.Bytes(), &node) != nil {
			t.Fatal("manifest listing rejected")
		}
		if node.StructType == "node" {
			nodes++
			if node.Type != "file" || node.Path != "/"+sourceexec.ManifestName(plan) {
				t.Fatal("manifest snapshot holds more than its manifest file", node.Path)
			}
		}
	}
	if nodes != 1 {
		t.Fatal("manifest snapshot node count differs", nodes)
	}
	data := f.l.run(t, 0, "dump", point.ID, "/"+sourceexec.ManifestName(plan))
	binding, entries, e := sourcemanifest.Read(bytes.NewReader(data))
	if e != nil {
		t.Fatal("manifest snapshot content rejected", e)
	}
	return point, binding, entries
}

// pointEntries projects one data snapshot's native tree below the source root
// onto the manifest model by walking the engine's own tree blobs. It is the
// test's own reading; the completion owner keeps its authenticated catalog
// projection.
func pointEntries(t *testing.T, f launcherFixture, id, root string) []sourcemanifest.Entry {
	t.Helper()
	type node struct {
		Name       string `json:"name"`
		Type       string `json:"type"`
		Size       uint64 `json:"size"`
		LinkTarget string `json:"linktarget"`
		Subtree    string `json:"subtree"`
	}
	tree := func(id string) []node {
		var blob struct {
			Nodes []node `json:"nodes"`
		}
		if json.Unmarshal(f.l.run(t, 0, "cat", "blob", id), &blob) != nil {
			t.Fatal("native tree rejected")
		}
		return blob.Nodes
	}
	var point struct {
		Tree string `json:"tree"`
	}
	if json.Unmarshal(f.l.run(t, 0, "cat", "snapshot", id), &point) != nil || !nativeID(point.Tree) {
		t.Fatal("native snapshot rejected")
	}
	current := point.Tree
	for _, part := range strings.Split(strings.TrimPrefix(root, "/"), "/") {
		next := ""
		for _, n := range tree(current) {
			if n.Name == part && n.Type == "dir" {
				next = n.Subtree
			}
		}
		if next == "" {
			t.Fatal("source root missing in native tree")
		}
		current = next
	}
	var entries []sourcemanifest.Entry
	var walk func(id, prefix string)
	walk = func(id, prefix string) {
		for _, n := range tree(id) {
			e := sourcemanifest.Entry{Path: prefix + n.Name, Kind: n.Type}
			switch n.Type {
			case "file":
				e.Size = n.Size
			case "symlink":
				e.LinkTarget = n.LinkTarget
			case "dir":
				walk(n.Subtree, e.Path+"/")
			}
			entries = append(entries, e)
		}
	}
	walk(current, "")
	return entries
}

func TestNativeSourceLauncherManifestRecordsSelectionBeforeData(t *testing.T) {
	f := newSourceLauncher(t)
	client, _ := metadataAgent(t, f.l, f.plan.Offer)
	if e := os.Symlink("kept.txt", filepath.Join(f.plan.Profile.Root, "kept-link")); e != nil {
		t.Fatal(e)
	}
	plan := manifestPlan(t, f)
	expected := expectedSelection(t, plan)
	if c, code := runLauncherMode(t, f, client, plan, "manifest"); code != 0 {
		t.Fatal("manifest mode failed", code, c.stderr.String())
	}
	if _, e := os.Lstat(filepath.Join(f.directory, sourceexec.ManifestName(plan))); !os.IsNotExist(e) {
		t.Fatal("private manifest file survived the run", e)
	}
	_, binding, entries := manifestPoint(t, f, plan)
	if binding.Instance != plan.Instance || binding.JobID != plan.Offer.JobID || binding.ExecutionID != plan.Offer.ExecutionID || binding.PolicyID != plan.Offer.PolicyID || binding.SourceID != plan.Profile.SourceID || binding.RepositoryID != plan.Profile.RepositoryID || binding.NativeRepositoryID != plan.NativeRepositoryID {
		t.Fatal("manifest header differs from the plan", binding)
	}
	if !reflect.DeepEqual(entries, expected) {
		t.Fatal("manifest differs from the selection", entries, expected)
	}
	for _, e := range entries {
		if e.Path == "cache" || strings.HasPrefix(e.Path, "cache/") {
			t.Fatal("excluded subtree recorded", e.Path)
		}
	}
	// The data run of the same execution matches its manifest exactly.
	if c, code := runLauncherMode(t, f, client, plan, "run"); code != 0 {
		t.Fatal("data run failed", code, c.stderr.String())
	}
	var data []snapshot
	for _, point := range labPoints(t, f) {
		if len(point.Tags) == 4 {
			data = append(data, point)
		}
	}
	if len(data) != 1 {
		t.Fatal("expected one data snapshot", len(data))
	}
	if e := sourcemanifest.Compare(entries, pointEntries(t, f, data[0].ID, plan.Profile.Root)); e != nil {
		t.Fatal("complete data point differs from its manifest", e)
	}
	f.l.run(t, 0, "check", "--read-data")
	t.Log("actual launcher manifest mode: held root walk, private runtime file, role-tagged native snapshot, file removed; complete data point matches exactly")
}

func TestNativeSourceLauncherManifestExposesUnreadableFile(t *testing.T) {
	f := newSourceLauncher(t)
	client, _ := metadataAgent(t, f.l, f.plan.Offer)
	denied := filepath.Join(f.plan.Profile.Root, "denied.txt")
	if e := os.WriteFile(denied, []byte("synthetic denied payload"), 0o600); e != nil {
		t.Fatal(e)
	}
	if e := os.Chmod(denied, 0); e != nil {
		t.Fatal(e)
	}
	plan := manifestPlan(t, f)
	if c, code := runLauncherMode(t, f, client, plan, "manifest"); code != 0 {
		t.Fatal("manifest mode failed on metadata-only walk", code, c.stderr.String())
	}
	_, _, entries := manifestPoint(t, f, plan)
	listed := false
	for _, e := range entries {
		listed = listed || (e.Path == "denied.txt" && e.Kind == "file" && e.Size == uint64(len("synthetic denied payload")))
	}
	if !listed {
		t.Fatal("manifest omitted the unreadable file")
	}
	c, code := runLauncherMode(t, f, client, plan, "run")
	if code == 0 {
		t.Fatal("data run with an unreadable file reported success")
	}
	summary, e := parseSummary(c.out.Bytes())
	if e != nil || summary.SnapshotID == "" {
		t.Skip("engine created no partial point; nothing left to compare", code)
	}
	if e := sourcemanifest.Compare(entries, pointEntries(t, f, summary.SnapshotID, plan.Profile.Root)); e == nil {
		t.Fatal("partial data point matched its manifest")
	}
	t.Logf("partial native point (engine exit %d) differs from the launcher manifest; the completion owner can fence it", code)
}

func TestNativeSourceLauncherManifestRefusesUnattributedPlan(t *testing.T) {
	f := newSourceLauncher(t)
	client, _ := metadataAgent(t, f.l, f.plan.Offer)
	for name, plan := range map[string]sourceexec.Plan{"no-instance": func() sourceexec.Plan {
		p := manifestPlan(t, f)
		p.Instance = ""
		return p
	}(), "no-native-identity": func() sourceexec.Plan {
		p := manifestPlan(t, f)
		p.NativeRepositoryID = ""
		return p
	}()} {
		if _, code := runLauncherMode(t, f, client, plan, "manifest"); code != 126 {
			t.Fatal(name, "unattributed manifest plan accepted", code)
		}
		if points := labPoints(t, f); len(points) != 0 {
			t.Fatal(name, "refused manifest plan created a snapshot")
		}
		if _, e := os.Lstat(filepath.Join(f.directory, sourceexec.ManifestName(plan))); !os.IsNotExist(e) {
			t.Fatal(name, "refused manifest plan left a file", e)
		}
	}
}

func TestNativeSourceLauncherManifestRefusesMissingSelection(t *testing.T) {
	f := newSourceLauncher(t)
	client, _ := metadataAgent(t, f.l, f.plan.Offer)
	plan := manifestPlan(t, f)
	plan.Profile.Paths = []string{"missing"}
	f.plan = plan
	if _, code := runLauncherMode(t, f, client, plan, "manifest"); code == 0 {
		t.Fatal("manifest for a missing selected path accepted")
	}
	if points := labPoints(t, f); len(points) != 0 {
		t.Fatal("missing selection created a snapshot")
	}
}

func TestNativeSourceLauncherManifestDetectsChangedSource(t *testing.T) {
	f := newSourceLauncher(t)
	client, _ := metadataAgent(t, f.l, f.plan.Offer)
	plan := manifestPlan(t, f)
	if _, code := runLauncherMode(t, f, client, plan, "manifest"); code != 0 {
		t.Fatal("manifest mode failed", code)
	}
	_, _, entries := manifestPoint(t, f, plan)
	if e := os.WriteFile(filepath.Join(plan.Profile.Root, "late.txt"), []byte("synthetic late"), 0o600); e != nil {
		t.Fatal(e)
	}
	c, code := runLauncherMode(t, f, client, plan, "run")
	summary, e := parseSummary(c.out.Bytes())
	if code != 0 || e != nil {
		t.Fatal("data run failed", code, e)
	}
	if e := sourcemanifest.Compare(entries, pointEntries(t, f, summary.SnapshotID, plan.Profile.Root)); e == nil {
		t.Fatal("source changed after the manifest but the point matched")
	}
}

func TestNativeSourceLauncherManifestRefusesExistingFile(t *testing.T) {
	f := newSourceLauncher(t)
	client, _ := metadataAgent(t, f.l, f.plan.Offer)
	plan := manifestPlan(t, f)
	planted := filepath.Join(f.directory, sourceexec.ManifestName(plan))
	if e := os.WriteFile(planted, []byte("planted"), 0o600); e != nil {
		t.Fatal(e)
	}
	if _, code := runLauncherMode(t, f, client, plan, "manifest"); code == 0 {
		t.Fatal("manifest mode wrote over an existing runtime file")
	}
	if points := labPoints(t, f); len(points) != 0 {
		t.Fatal("refused manifest run created a snapshot")
	}
	if data, e := os.ReadFile(planted); e != nil || string(data) != "planted" {
		t.Fatal("refused manifest run changed or removed a file it did not create", e)
	}
}

// dataPoints keeps the four-tag data snapshots of a native inventory and
// drops launcher manifest snapshots.
func dataPoints(points []snapshot) []snapshot {
	var data []snapshot
	for _, point := range points {
		if len(point.Tags) == 4 {
			data = append(data, point)
		}
	}
	return data
}
