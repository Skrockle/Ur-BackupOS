package restic

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/restoretarget"
	"ur-backupos/internal/state"
)

const secondBoot = "66666666-7777-4888-9999-aaaaaaaaaaaa"

type interruptedJournal struct {
	path  string
	b     restorebinding.Binding
	start restoreStartRecord
}

func newInterruptedJournal(t *testing.T) *interruptedJournal {
	t.Helper()
	cfg, b, _ := destinationFixture(t)
	s := testRestoreStart()
	s.PolicyID = b.PolicyID()
	if err := os.Mkdir(cfg.RuntimeDirectory, 0o700); err != nil {
		t.Fatal(err)
	}
	j := &interruptedJournal{path: filepath.Join(cfg.RuntimeDirectory, "restore-target-"+s.ExecutionID), b: b}
	box, err := restoretarget.Prepare(j.path, b, s.target())
	if err != nil {
		t.Fatal(err)
	}
	s.TargetIdentity = box.Identity()
	box.Close()
	j.start = s
	return j
}

func (j *interruptedJournal) box(t *testing.T, use func(parent *os.Root, name string) error) {
	t.Helper()
	parent, err := j.b.OpenParent()
	if err != nil {
		t.Fatal(err)
	}
	defer parent.Close()
	if err := use(parent, "restore-"+j.start.ExecutionID); err != nil {
		t.Fatal(err)
	}
}

func (j *interruptedJournal) file(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(j.path, name), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func fillBox(parent *os.Root, name string) error {
	return parent.WriteFile(filepath.Join(name, "partial"), []byte("half"), 0o600)
}

func replaceBox(parent *os.Root, name string) error {
	if err := parent.Rename(name, "moved"); err != nil {
		return err
	}
	return parent.Mkdir(name, 0o700)
}

// Only another start of the machine replaces the receipt of the ended process.
func TestRestoreCutOffByAPowerLossIsNarrow(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private journals unsupported")
	}
	if restoretarget.CurrentBoot() == "" {
		t.Skip("no start id on this system")
	}
	for _, tc := range []struct {
		name   string
		boot   string
		before func(*restoreStartRecord)
		after  func(*testing.T, *interruptedJournal)
		ended  bool
	}{
		{name: "machine started again", boot: secondBoot, ended: true},
		{name: "partial files in the box", boot: secondBoot, ended: true, after: func(t *testing.T, j *interruptedJournal) { j.box(t, fillBox) }},
		{name: "only the server died", boot: restoretarget.CurrentBoot()},
		{name: "current start unknown", boot: ""},
		{name: "current start malformed", boot: "x"},
		{name: "half-written receipt", boot: secondBoot, after: func(t *testing.T, j *interruptedJournal) {
			if err := os.Mkdir(filepath.Join(j.path, "process"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "unknown entry", boot: secondBoot, after: func(t *testing.T, j *interruptedJournal) { j.file(t, "note") }},
		{name: "reservation missing", boot: secondBoot, after: func(t *testing.T, j *interruptedJournal) {
			if err := os.Remove(filepath.Join(j.path, "reservation.json")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "box missing", boot: secondBoot, after: func(t *testing.T, j *interruptedJournal) {
			j.box(t, func(parent *os.Root, name string) error { return parent.Remove(name) })
		}},
		{name: "box replaced", boot: secondBoot, after: func(t *testing.T, j *interruptedJournal) { j.box(t, replaceBox) }},
		{name: "record names another box", boot: secondBoot, before: func(s *restoreStartRecord) { s.TargetIdentity = strings.Repeat("0", 64) }},
		{name: "another attempt", boot: secondBoot, before: func(s *restoreStartRecord) { s.Attempt = 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := newInterruptedJournal(t)
			if tc.before != nil {
				tc.before(&j.start)
			}
			if err := writeRestoreBundle(filepath.Join(j.path, "start"), "restic-restore-start-v1", "start.json", j.start); err != nil {
				t.Fatal(err)
			}
			if tc.after != nil {
				tc.after(t, j)
			}
			if got := interruptedRestoreJournal(j.path, j.b, j.start, tc.boot); got != tc.ended {
				t.Fatal("interrupted", got)
			}
			if endedRestoreJournal(j.path, j.b, j.start) {
				t.Fatal("missing receipt accepted as an ended process")
			}
		})
	}
}

// Without a start record nothing ever wrote into the box. Only a restart of the
// machine confines it to its plan.
func TestReservedBoxWithoutStartIsNarrow(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private journals unsupported")
	}
	if restoretarget.CurrentBoot() == "" {
		t.Skip("no start id on this system")
	}
	for _, tc := range []struct {
		name      string
		sameBoot  bool
		edit      func(*testing.T, *interruptedJournal)
		unstarted bool
	}{
		{name: "empty box", unstarted: true},
		{name: "only the server died", sameBoot: true},
		{name: "files in the box", edit: func(t *testing.T, j *interruptedJournal) { j.box(t, fillBox) }},
		{name: "half-written start", edit: func(t *testing.T, j *interruptedJournal) {
			if err := os.Mkdir(filepath.Join(j.path, "start"), 0o700); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "half-written reservation", edit: func(t *testing.T, j *interruptedJournal) {
			if err := os.Remove(filepath.Join(j.path, ".complete")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "box never confirmed", edit: func(t *testing.T, j *interruptedJournal) {
			if err := os.RemoveAll(filepath.Join(j.path, "ready")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "unknown entry", edit: func(t *testing.T, j *interruptedJournal) { j.file(t, "note") }},
		{name: "box replaced", edit: func(t *testing.T, j *interruptedJournal) { j.box(t, replaceBox) }},
		{name: "another job", edit: func(_ *testing.T, j *interruptedJournal) { j.start.JobID = "other-job" }},
		{name: "another request", edit: func(_ *testing.T, j *interruptedJournal) { j.start.IntentDigest = strings.Repeat("0", 64) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := newInterruptedJournal(t)
			if tc.edit != nil {
				tc.edit(t, j)
			}
			boot := secondBoot
			if tc.sameBoot {
				boot = restoretarget.CurrentBoot()
			}
			if got := unstartedRestoreJournal(j.path, j.b, j.start.target(), boot); got != tc.unstarted {
				t.Fatal("unstarted", got)
			}
		})
	}
}

func TestStartRecordBelongsToOneExecutionOnly(t *testing.T) {
	_, b, _ := destinationFixture(t)
	request := state.RestoreRequest{DestinationID: b.ID()}
	s := testRestoreStart()
	s.PolicyID, s.IntentDigest, s.DestinationDigest = b.PolicyID(), objectDigest(request), b.Fingerprint()
	c := state.Claim{ID: s.JobID, PolicyID: s.PolicyID, ExecutionID: s.ExecutionID, Attempt: s.Attempt}
	if !s.belongs(s.Instance, c, request, b) {
		t.Fatal("own record refused")
	}
	for name, edit := range map[string]func(*restoreStartRecord){
		"instance":    func(r *restoreStartRecord) { r.Instance = strings.Repeat("0", 32) },
		"job":         func(r *restoreStartRecord) { r.JobID = "other-job" },
		"plan":        func(r *restoreStartRecord) { r.PolicyID = "other" },
		"execution":   func(r *restoreStartRecord) { r.ExecutionID = strings.Repeat("0", 32) },
		"attempt":     func(r *restoreStartRecord) { r.Attempt++ },
		"request":     func(r *restoreStartRecord) { r.IntentDigest = strings.Repeat("0", 64) },
		"destination": func(r *restoreStartRecord) { r.DestinationDigest = strings.Repeat("0", 64) },
	} {
		other := s
		edit(&other)
		if other.belongs(s.Instance, c, request, b) {
			t.Error("foreign record accepted:", name)
		}
	}
}
