package restoretarget

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/testsupport"
)

func fixture(t *testing.T) (string, string, restorebinding.Binding, Request) {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("private target unsupported")
	}
	base := testsupport.TempDir(t)
	parent := filepath.Join(base, "destination")
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(base, "profile")
	protected := []string{filepath.Join(base, "journal")}
	if err := os.Mkdir(protected[0], 0700); err != nil {
		t.Fatal(err)
	}
	if err := restorebinding.Initialize(profile, []restorebinding.Registration{{ID: "target", PolicyID: "daily", SourceID: "source", RepositoryID: "repo", Root: parent}}, protected); err != nil {
		t.Fatal(err)
	}
	registry, err := restorebinding.Open(profile, protected)
	if err != nil {
		t.Fatal(err)
	}
	b, err := registry.Lookup("target", "daily")
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(protected[0], "execution"), parent, b, Request{JobID: "restore-job", PolicyID: "daily", ExecutionID: strings.Repeat("a", 32), Attempt: 1, IntentDigest: strings.Repeat("b", 64)}
}
func TestFreshBoxIsExclusiveAndReopenCannotGrantFreshness(t *testing.T) {
	journal, parent, b, r := fixture(t)
	box, err := Prepare(journal, b, r)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close()
	if err := box.CheckFresh(); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 1 {
		t.Fatal("one box required", err)
	}
	if duplicate, err := Prepare(journal, b, r); err == nil {
		duplicate.Close()
		t.Fatal("existing execution reused")
	}
	reopened, err := Open(journal, b, r)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if reopened.CheckFresh() == nil {
		t.Fatal("restart minted fresh authority")
	}
	root, err := box.Root()
	if err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("partial-data", []byte("retain"), 0600); err != nil {
		t.Fatal(err)
	}
	if box.CheckFresh() == nil {
		t.Fatal("nonempty box appeared fresh")
	}
	data, err := os.ReadFile(filepath.Join(parent, entries[0].Name(), "partial-data"))
	if err != nil || string(data) != "retain" {
		t.Fatal("partial data changed", err)
	}
	other := r
	other.Attempt++
	if candidate, err := Open(journal, b, other); err == nil {
		candidate.Close()
		t.Fatal("different attempt reopened box")
	}
}
func TestIncompleteReservationAndPreexistingBoxNeverResume(t *testing.T) {
	journal, parent, b, r := fixture(t)
	if err := os.Mkdir(filepath.Join(parent, "restore-"+r.ExecutionID), 0700); err != nil {
		t.Fatal(err)
	}
	if box, err := Prepare(journal, b, r); err == nil {
		box.Close()
		t.Fatal("existing empty box taken over")
	}
	if box, err := Open(journal, b, r); err == nil {
		box.Close()
		t.Fatal("incomplete reservation resumed")
	}
	if box, err := Prepare(journal, b, r); err == nil {
		box.Close()
		t.Fatal("failed reservation retried")
	}
}

func TestBoxSwapAndParentSwapRejectHeldAndReopenedViews(t *testing.T) {
	for _, swapParent := range []bool{false, true} {
		t.Run(fmt.Sprint(swapParent), func(t *testing.T) {
			journal, parent, b, r := fixture(t)
			box, err := Prepare(journal, b, r)
			if err != nil {
				t.Fatal(err)
			}
			defer box.Close()
			path := filepath.Join(parent, "restore-"+r.ExecutionID)
			if swapParent {
				path = parent
			}
			if os.Rename(path, path+"-original") != nil || os.Mkdir(path, 0700) != nil {
				t.Fatal("swap")
			}
			if box.CheckFresh() == nil {
				t.Fatal("held box accepted replaced path")
			}
			if replacement, err := Open(journal, b, r); err == nil {
				replacement.Close()
				t.Fatal("replacement root accepted")
			}
		})
	}
}
func TestTakeFreshIsSingleUseEvenWithConcurrentCallers(t *testing.T) {
	journal, _, b, r := fixture(t)
	box, err := Prepare(journal, b, r)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close()
	var wg sync.WaitGroup
	accepted := make(chan bool, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			f, e := box.TakeFresh()
			if e == nil {
				f.Close()
			}
			accepted <- e == nil
		}()
	}
	wg.Wait()
	close(accepted)
	count := 0
	for ok := range accepted {
		if ok {
			count++
		}
	}
	if count != 1 {
		t.Fatal("multiple launch descriptors", count)
	}
	if box.CheckFresh() == nil {
		t.Fatal("consumed launch remained fresh")
	}
}
func TestFlushFailureRetainsReservationAndBox(t *testing.T) {
	journal, parent, b, r := fixture(t)
	if box, err := prepare(journal, b, r, CurrentBoot(), func(*os.Root) error { return errors.New("synthetic flush failure") }); err == nil {
		box.Close()
		t.Fatal("failed flush published target")
	}
	if _, err := os.Stat(filepath.Join(parent, "restore-"+r.ExecutionID)); err != nil {
		t.Fatal("failed target removed", err)
	}
	if box, err := Open(journal, b, r); err == nil {
		box.Close()
		t.Fatal("failed flush minted ready")
	}
	if box, err := Prepare(journal, b, r); err == nil {
		box.Close()
		t.Fatal("failed flush silently retried")
	}
}
func TestSymlinkBoxAndOverlappingJournalAreRejected(t *testing.T) {
	journal, parent, b, r := fixture(t)
	outside := filepath.Join(filepath.Dir(parent), "outside")
	if os.Mkdir(outside, 0700) != nil {
		t.Fatal("mkdir")
	}
	if os.Symlink(outside, filepath.Join(parent, "restore-"+r.ExecutionID)) != nil {
		t.Fatal("symlink")
	}
	if box, err := Prepare(journal, b, r); err == nil {
		box.Close()
		t.Fatal("symlink accepted")
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("outside target mutated", err)
	}
	if box, err := Prepare(filepath.Join(parent, "journal"), b, r); err == nil {
		box.Close()
		t.Fatal("worker could modify journal")
	}
	if _, err := os.Stat(filepath.Join(parent, "journal")); !os.IsNotExist(err) {
		t.Fatal("overlapping journal created")
	}
}

func TestMissingReadyJournalCannotReleaseFreshDescriptor(t *testing.T) {
	journal, _, b, r := fixture(t)
	box, err := Prepare(journal, b, r)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close()
	marker := filepath.Join(journal, "ready", ".complete")
	if err := os.Rename(marker, filepath.Join(filepath.Dir(journal), "held-ready-marker")); err != nil {
		t.Fatal(err)
	}
	if f, err := box.TakeFresh(); err == nil {
		f.Close()
		t.Fatal("missing durable ready journal granted launch descriptor")
	}
}

func TestTargetCrashHelper(t *testing.T) {
	if os.Getenv("URBACKUPOS_TARGET_CRASH") != "1" {
		t.Skip("dedicated crash child")
	}
	journal := os.Getenv("URBACKUPOS_TARGET_CRASH_JOURNAL")
	profile := os.Getenv("URBACKUPOS_TARGET_CRASH_PROFILE")
	var r Request
	if json.Unmarshal([]byte(os.Getenv("URBACKUPOS_TARGET_CRASH_REQUEST")), &r) != nil {
		os.Exit(91)
	}
	registry, err := restorebinding.Open(profile, []string{filepath.Dir(journal)})
	if err != nil {
		os.Exit(92)
	}
	binding, err := registry.Lookup("target", "daily")
	if err != nil {
		os.Exit(93)
	}
	_, _ = prepare(journal, binding, r, CurrentBoot(), func(*os.Root) error { os.Exit(0); return nil })
	os.Exit(94)
}
func TestProcessLossAfterMkdirRetainsBlockedReservation(t *testing.T) {
	journal, parent, b, r := fixture(t)
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "-test.run=^TestTargetCrashHelper$")
	cmd.Env = append(os.Environ(), "URBACKUPOS_TARGET_CRASH=1", "URBACKUPOS_TARGET_CRASH_JOURNAL="+journal, "URBACKUPOS_TARGET_CRASH_PROFILE="+filepath.Join(filepath.Dir(parent), "profile"), "URBACKUPOS_TARGET_CRASH_REQUEST="+string(encoded))
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatal("crash helper did not reach intended phase", err, string(output))
	}
	if _, err := os.Stat(filepath.Join(parent, "restore-"+r.ExecutionID)); err != nil {
		t.Fatal("crash lost target", err)
	}
	if box, err := Open(journal, b, r); err == nil {
		box.Close()
		t.Fatal("crash created ready authority")
	}
	if box, err := Prepare(journal, b, r); err == nil {
		box.Close()
		t.Fatal("crashed execution silently retried")
	}
}

func TestInvalidTargetBindingAndRequestHaveNoFilesystemEffect(t *testing.T) {
	journal, parent, b, r := fixture(t)
	for _, mutate := range []func(*Request){func(r *Request) { r.ExecutionID = "../escape" }, func(r *Request) { r.IntentDigest = "untrusted" }, func(r *Request) { r.PolicyID = "foreign" }, func(r *Request) { r.Attempt = 4 }, func(r *Request) { r.JobID = "../job" }} {
		bad := r
		mutate(&bad)
		if box, err := Prepare(journal, b, bad); err == nil {
			box.Close()
			t.Fatal("invalid request created target")
		}
	}
	if box, err := Prepare(journal, restorebinding.Binding{}, r); err == nil {
		box.Close()
		t.Fatal("unbound target created")
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 0 {
		t.Fatal("invalid input wrote destination", err)
	}
	if _, err := os.Stat(journal); !os.IsNotExist(err) {
		t.Fatal("invalid input wrote journal")
	}
}

func TestRestoredRootPermissionsPreserveInspectionButNeverFreshness(t *testing.T) {
	journal, _, binding, request := fixture(t)
	box, err := Prepare(journal, binding, request)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close()
	fd, err := box.TakeFresh()
	if err != nil {
		t.Fatal(err)
	}
	fd.Close()
	root, err := box.Root()
	if err != nil {
		t.Fatal(err)
	}
	if err := root.Chmod(".", 0755); err != nil {
		t.Fatal(err)
	}
	if _, err := box.Root(); err != nil {
		t.Fatal("legitimate restored root permissions blocked held inspection", err)
	}
	reopened, err := Open(journal, binding, request)
	if err != nil {
		t.Fatal("restored root could not reopen for inspection", err)
	}
	defer reopened.Close()
	if reopened.CheckFresh() == nil || box.CheckFresh() == nil {
		t.Fatal("restored root minted new fresh authority")
	}
}
