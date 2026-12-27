package restic

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restoretarget"
	"ur-backupos/internal/state"
	"ur-backupos/internal/testsupport"
)

func completionFixture() (restoreStartRecord, restoreProcessRecord, restoreRootRecord, restoreVerificationCheck, restoreVerificationResult, restoreCompletionRecord) {
	s := testRestoreStart()
	p := restoreProcessRecord{Format: 1, StartDigest: objectDigest(s), Exit: 0, Started: true, Quiescent: true}
	r := restoreRootRecord{1, objectDigest(s), objectDigest(p), strings.Repeat("c", 64)}
	c := restoreVerificationCheck{1, objectDigest(s), objectDigest(p), objectDigest(r), strings.Repeat("d", 64), 0, 0, 0}
	v := restoreVerificationResult{1, objectDigest(c), strings.Repeat("e", 64), time.Unix(1700000100, 123456789).UTC(), 0}
	done := restoreCompletionRecord{1, objectDigest(s), objectDigest(p), objectDigest(r), objectDigest(c), objectDigest(v), strings.Repeat("1", 64), strings.Repeat("2", 64), s.TargetIdentity, time.Unix(1700000100, 123456789).UTC(), 0, false, 0, 0}
	return s, p, r, c, v, done
}
func TestRestoreCompletionRequiresEntireBoundEvidenceAndExplicitFacts(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private journals unsupported")
	}
	s, p, r, c, v, done := completionFixture()
	raw, _ := json.Marshal(done)
	if _, err := decodeRestoreCompletion(raw, s, p, r, c, v); err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	json.Unmarshal(raw, &fields)
	for key := range fields {
		t.Run(key, func(t *testing.T) {
			for _, mode := range []string{"missing", "null"} {
				var changed map[string]json.RawMessage
				json.Unmarshal(raw, &changed)
				if mode == "missing" {
					delete(changed, key)
				} else {
					changed[key] = json.RawMessage("null")
				}
				data, _ := json.Marshal(changed)
				if _, err := decodeRestoreCompletion(data, s, p, r, c, v); err == nil {
					t.Fatal("incomplete completion accepted", mode)
				}
			}
		})
	}
	for _, edit := range []func(*restoreCompletionRecord){func(x *restoreCompletionRecord) { x.StartDigest = strings.Repeat("0", 64) }, func(x *restoreCompletionRecord) { x.VerificationDigest = strings.Repeat("0", 64) }, func(x *restoreCompletionRecord) { x.TargetIdentity = strings.Repeat("0", 64) }, func(x *restoreCompletionRecord) { x.SourceTime = time.Time{} }, func(x *restoreCompletionRecord) { x.SnapshotID = "short" }} {
		x := done
		edit(&x)
		data, _ := json.Marshal(x)
		if _, err := decodeRestoreCompletion(data, s, p, r, c, v); err == nil {
			t.Fatal("changed completion accepted")
		}
	}
	path := filepath.Join(testsupport.TempDir(t), "completion")
	if err := writeRestoreBundle(path, "restic-restore-completion-v1", "result.json", done); err != nil {
		t.Fatal(err)
	}
	if err := writeRestoreBundle(path, "restic-restore-completion-v1", "result.json", done); err == nil {
		t.Fatal("completion overwritten")
	}
}

func TestRestoreEvidenceCacheRejectsReboundReadyIdentity(t *testing.T) {
	cfg, b, base := destinationFixture(t)
	s, _, _, _, _, _ := completionFixture()
	request := restoretarget.Request{JobID: s.JobID, PolicyID: b.PolicyID(), ExecutionID: s.ExecutionID, Attempt: 1, IntentDigest: s.IntentDigest}
	s.PolicyID = b.PolicyID()
	journal := filepath.Join(cfg.RuntimeDirectory, "restore-target-"+s.ExecutionID)
	if err := os.Mkdir(cfg.RuntimeDirectory, 0700); err != nil {
		t.Fatal(err)
	}
	box, err := restoretarget.Prepare(journal, b, request)
	if err != nil {
		t.Fatal(err)
	}
	root, err := box.Root()
	if err != nil {
		t.Fatal(err)
	}
	info, err := root.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	s.TargetIdentity, err = privatefs.DirectoryIdentity(info)
	if err != nil {
		t.Fatal(err)
	}
	box.Close()
	process := restoreProcessRecord{Format: 1, StartDigest: objectDigest(s), Exit: 0, Started: true, Quiescent: true}
	meta := restoreRootRecord{1, objectDigest(s), objectDigest(process), strings.Repeat("a", 64)}
	check := restoreVerificationCheck{1, objectDigest(s), objectDigest(process), objectDigest(meta), strings.Repeat("b", 64), 0, 0, 0}
	verification := restoreVerificationResult{1, objectDigest(check), strings.Repeat("c", 64), time.Now().UTC(), 0}
	done := restoreCompletionRecord{1, objectDigest(s), objectDigest(process), objectDigest(meta), objectDigest(check), objectDigest(verification), strings.Repeat("d", 64), strings.Repeat("e", 64), s.TargetIdentity, time.Now().UTC(), 0, false, 0, 0}
	for _, item := range []struct {
		dir, kind, member string
		value             any
	}{{"start", "restic-restore-start-v1", "start.json", s}, {"process", "restic-restore-process-v1", "process.json", process}, {"root-check", "restic-restore-root-check-v1", "root.json", meta}, {"root-metadata", "restic-restore-root-metadata-v1", "root.json", meta}, {"verify-check", "restic-restore-verify-check-v1", "check.json", check}, {"verification", "restic-restore-verification-v1", "result.json", verification}, {"completion", "restic-restore-completion-v1", "result.json", done}} {
		if err := writeRestoreBundle(filepath.Join(journal, item.dir), item.kind, item.member, item.value); err != nil {
			t.Fatal(err)
		}
	}
	proof := restoreEvidence{claim: state.Claim{Job: state.Job{ID: s.JobID, PolicyID: s.PolicyID}, ExecutionID: s.ExecutionID, Attempt: 1}, destination: b, start: s, process: process, root: meta, check: check, verification: verification, completion: &done}
	if !proof.unchanged(journal) {
		t.Fatal("complete protected evidence unavailable")
	}
	files, err := privatefs.ReadBoundedBundle(filepath.Join(journal, "ready"), "restore-target-ready-v1", []string{"ready.json"}, 4096)
	if err != nil {
		t.Fatal(err)
	}
	var ready map[string]any
	if json.Unmarshal(files["ready.json"], &ready) != nil {
		t.Fatal("ready unreadable")
	}
	parent, err := b.OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(parent.Name(), "restore-"+s.ExecutionID)
	parent.Close()
	if err := os.Rename(path, filepath.Join(base, "original-complete-target")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	actual, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := privatefs.DirectoryIdentity(actual)
	if err != nil {
		t.Fatal(err)
	}
	ready["root_identity"] = replacement
	if err := os.Rename(filepath.Join(journal, "ready"), filepath.Join(base, "original-ready")); err != nil {
		t.Fatal(err)
	}
	if err := writeRestoreBundle(filepath.Join(journal, "ready"), "restore-target-ready-v1", "ready.json", ready); err != nil {
		t.Fatal(err)
	}
	if proof.unchanged(journal) {
		t.Fatal("completion cache accepted rewritten ready binding to replacement target")
	}
}

func FuzzRestoreCompletion(f *testing.F) {
	s, p, r, c, v, done := completionFixture()
	raw, _ := json.Marshal(done)
	f.Add(raw)
	f.Add([]byte(`{}`))
	f.Add([]byte(`null`))
	f.Add([]byte(`{"format":1,"format":1}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		parsed, err := decodeRestoreCompletion(data, s, p, r, c, v)
		if err != nil {
			return
		}
		canonical, err := json.Marshal(parsed)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodeRestoreCompletion(canonical, s, p, r, c, v); err != nil {
			t.Fatal("accepted receipt cannot round-trip", err)
		}
	})
}
