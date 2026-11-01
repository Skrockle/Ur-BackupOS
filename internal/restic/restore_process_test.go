package restic

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/sourceexec"
	"ur-backupos/internal/testsupport"
)

func testRestoreStart() restoreStartRecord {
	return restoreStartRecord{Format: 1, Instance: strings.Repeat("a", 32), JobID: "restore-job", PolicyID: "daily", ExecutionID: strings.Repeat("b", 32), Attempt: 1, IntentDigest: strings.Repeat("c", 64), DestinationDigest: strings.Repeat("d", 64), TargetIdentity: strings.Repeat("e", 64), PlanDigest: strings.Repeat("f", 64)}
}
func TestRestoreProcessRecordRequiresBoundStartAndConservativeFacts(t *testing.T) {
	start := testRestoreStart()
	good := restoreProcessRecord{Format: 1, StartDigest: objectDigest(start), Exit: 0, Started: true, Quiescent: true}
	raw, _ := json.Marshal(good)
	if _, err := decodeRestoreProcess(raw, start); err != nil {
		t.Fatal(err)
	}
	for _, edit := range []func(*restoreProcessRecord){func(r *restoreProcessRecord) { r.StartDigest = strings.Repeat("0", 64) }, func(r *restoreProcessRecord) { r.Started = false }, func(r *restoreProcessRecord) { r.Quiescent = false }, func(r *restoreProcessRecord) { r.Exit = 12 }} {
		bad := good
		edit(&bad)
		raw, _ := json.Marshal(bad)
		if _, err := decodeRestoreProcess(raw, start); err == nil {
			t.Fatal("invalid process success facts accepted")
		}
	}
	var fields map[string]json.RawMessage
	json.Unmarshal(raw, &fields)
	delete(fields, "exit")
	missing, _ := json.Marshal(fields)
	if _, err := decodeRestoreProcess(missing, start); err == nil {
		t.Fatal("missing explicit process fact accepted")
	}
	unknown := good
	unknown.Quiescent = false
	unknown.Error = "uncertain"
	raw, _ = json.Marshal(unknown)
	if _, err := decodeRestoreProcess(raw, start); err != nil {
		t.Fatal("conservative unknown lost", err)
	}
}

func TestRestorePlanDigestExcludesOnlyRenewableLease(t *testing.T) {
	p := sourceexec.RestorePlan{Format: 1, Offer: agentwire.Offer{ExecutionID: strings.Repeat("a", 32), LeaseUntil: time.Now().UTC().Add(time.Minute)}}
	original := restorePlanDigest(p)
	p.Offer.LeaseUntil = p.Offer.LeaseUntil.Add(time.Minute)
	if restorePlanDigest(p) != original {
		t.Fatal("lease renewal changed immutable plan binding")
	}
	p.Offer.StartBefore = time.Now().UTC().Add(time.Second)
	if restorePlanDigest(p) == original {
		t.Fatal("start window lost from immutable binding")
	}
}

func TestRestoreProcessJournalReopensAndRejectsChangedOrExtraEvidence(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private journal unsupported")
	}
	base := testsupport.TempDir(t)
	start := testRestoreStart()
	startPath := filepath.Join(base, "start")
	if err := writeRestoreBundle(startPath, "restic-restore-start-v1", "start.json", start); err != nil {
		t.Fatal(err)
	}
	if err := readRestoreStart(startPath, start); err != nil {
		t.Fatal(err)
	}
	changed := start
	changed.Attempt++
	if readRestoreStart(startPath, changed) == nil {
		t.Fatal("another attempt acquired start record")
	}
	if writeRestoreBundle(startPath, "restic-restore-start-v1", "start.json", changed) == nil {
		t.Fatal("start journal overwritten")
	}
	result := restoreProcessRecord{Format: 1, StartDigest: objectDigest(start), Exit: 0, Started: true, Quiescent: true}
	processPath := filepath.Join(base, "process")
	if err := writeRestoreBundle(processPath, "restic-restore-process-v1", "process.json", result); err != nil {
		t.Fatal(err)
	}
	actual, err := readRestoreProcess(processPath, start)
	if err != nil || actual != result {
		t.Fatal("process facts changed on read", err)
	}
	if err := os.WriteFile(filepath.Join(processPath, "unexpected"), []byte("synthetic unknown record"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readRestoreProcess(processPath, start); err == nil {
		t.Fatal("unknown evidence silently ignored")
	}
}
