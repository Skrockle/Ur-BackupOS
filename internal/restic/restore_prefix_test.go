package restic

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/restoretarget"
)

// Only an ended execution with a gapless chain of valid, bound records and its
// own box confines the block to its plan. Everything else stays global.
func TestEndedRestoreJournalIsNarrow(t *testing.T) {
	prepare := func(t *testing.T) (string, restorebinding.Binding, restoreStartRecord) {
		cfg, b, _ := destinationFixture(t)
		s, _, _, _, _, _ := completionFixture()
		s.PolicyID, s.Attempt = b.PolicyID(), 1
		if err := os.Mkdir(cfg.RuntimeDirectory, 0o700); err != nil {
			t.Fatal(err)
		}
		journal := filepath.Join(cfg.RuntimeDirectory, "restore-target-"+s.ExecutionID)
		box, err := restoretarget.Prepare(journal, b, restoretarget.Request{JobID: s.JobID, PolicyID: s.PolicyID, ExecutionID: s.ExecutionID, Attempt: 1, IntentDigest: s.IntentDigest})
		if err != nil {
			t.Fatal(err)
		}
		if s.TargetIdentity, err = restoreBoxIdentity(box); err != nil {
			t.Fatal(err)
		}
		box.Close()
		return journal, b, s
	}
	if !privatefs.Supported() {
		t.Skip("private journals unsupported")
	}
	for _, tc := range []struct {
		name    string
		records int // start, process, root-check, root-metadata, verify-check, verification
		edit    func(*restoreProcessRecord, *restoreRootRecord, *restoreVerificationCheck)
		after   func(t *testing.T, journal string, b restorebinding.Binding, s *restoreStartRecord)
		ended   bool
	}{
		{name: "process", records: 2, ended: true},
		{name: "engine failed", records: 2, ended: true, edit: func(p *restoreProcessRecord, _ *restoreRootRecord, _ *restoreVerificationCheck) {
			p.Exit, p.Error = 1, "engine"
		}},
		{name: "root check", records: 3, ended: true},
		{name: "root metadata", records: 4, ended: true},
		{name: "content check", records: 5, ended: true},
		{name: "all records", records: 6},
		{name: "no process receipt", records: 1},
		{name: "process not confirmed ended", records: 2, edit: func(p *restoreProcessRecord, _ *restoreRootRecord, _ *restoreVerificationCheck) {
			p.Exit, p.Error, p.Quiescent = -1, "uncertain", false
		}},
		{name: "foreign root record", records: 3, edit: func(_ *restoreProcessRecord, r *restoreRootRecord, _ *restoreVerificationCheck) {
			r.ProcessDigest = strings.Repeat("0", 64)
		}},
		{name: "foreign content check", records: 5, edit: func(_ *restoreProcessRecord, _ *restoreRootRecord, c *restoreVerificationCheck) {
			c.RootDigest = strings.Repeat("0", 64)
		}},
		{name: "unknown entry", records: 3, after: func(t *testing.T, journal string, _ restorebinding.Binding, _ *restoreStartRecord) {
			if err := os.WriteFile(filepath.Join(journal, "note"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "damaged record", records: 3, after: func(t *testing.T, journal string, _ restorebinding.Binding, _ *restoreStartRecord) {
			if err := os.WriteFile(filepath.Join(journal, "root-check", "root.json"), []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "gap", records: 4, after: func(t *testing.T, journal string, _ restorebinding.Binding, _ *restoreStartRecord) {
			if err := os.RemoveAll(filepath.Join(journal, "root-check")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "box missing", records: 3, after: func(t *testing.T, _ string, b restorebinding.Binding, s *restoreStartRecord) {
			parent, err := b.OpenParent()
			if err != nil {
				t.Fatal(err)
			}
			defer parent.Close()
			if err := parent.Remove("restore-" + s.ExecutionID); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "other box", records: 3, after: func(_ *testing.T, _ string, _ restorebinding.Binding, s *restoreStartRecord) {
			s.TargetIdentity = strings.Repeat("0", 64)
		}},
		{name: "other attempt", records: 3, after: func(_ *testing.T, _ string, _ restorebinding.Binding, s *restoreStartRecord) {
			s.Attempt = 2
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			journal, b, s := prepare(t)
			process := restoreProcessRecord{Format: 1, StartDigest: objectDigest(s), Started: true, Quiescent: true}
			root := restoreRootRecord{1, objectDigest(s), "", strings.Repeat("a", 64)}
			check := restoreVerificationCheck{1, objectDigest(s), "", "", strings.Repeat("b", 64), 0, 0, 0}
			if tc.edit != nil {
				tc.edit(&process, &root, &check)
			}
			if root.ProcessDigest == "" {
				root.ProcessDigest = objectDigest(process)
			}
			check.ProcessDigest = objectDigest(process)
			if check.RootDigest == "" {
				check.RootDigest = objectDigest(root)
			}
			for _, item := range []struct {
				dir, kind, member string
				value             any
			}{{"start", "restic-restore-start-v1", "start.json", s}, {"process", "restic-restore-process-v1", "process.json", process}, {"root-check", "restic-restore-root-check-v1", "root.json", root}, {"root-metadata", "restic-restore-root-metadata-v1", "root.json", root}, {"verify-check", "restic-restore-verify-check-v1", "check.json", check}, {"verification", "restic-restore-verification-v1", "result.json", struct{}{}}}[:tc.records] {
				if err := writeRestoreBundle(filepath.Join(journal, item.dir), item.kind, item.member, item.value); err != nil {
					t.Fatal(err)
				}
			}
			if tc.after != nil {
				tc.after(t, journal, b, &s)
			}
			if got := endedRestoreJournal(journal, b, s); got != tc.ended {
				t.Fatal("ended", got)
			}
		})
	}
}
