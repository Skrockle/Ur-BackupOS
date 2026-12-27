//go:build linux && amd64

package restic

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestOnlyTheServiceUserMayOwnTheTarget(t *testing.T) {
	uid, gid := uint32(os.Geteuid()), uint32(os.Getegid())
	for _, tc := range []struct {
		name           string
		target, saved  [2]uint32
		strict, mapped bool
	}{
		{"same user", [2]uint32{uid, gid}, [2]uint32{uid, gid}, true, true},
		{"saved user is another", [2]uint32{uid, gid}, [2]uint32{uid + 1, gid + 1}, false, true},
		{"saved user is root", [2]uint32{uid, gid}, [2]uint32{0, 0}, false, true},
		{"target belongs to the saved user", [2]uint32{uid + 1, gid + 1}, [2]uint32{uid + 1, gid + 1}, false, false},
		{"target belongs to a third user", [2]uint32{uid + 2, gid}, [2]uint32{uid + 1, gid}, false, false},
		{"target has another group", [2]uint32{uid, gid + 2}, [2]uint32{uid + 1, gid + 1}, false, false},
	} {
		st := unix.Stat_t{Uid: tc.target[0], Gid: tc.target[1]}
		if restoredOwner(st, tc.saved[0], tc.saved[1], false) != tc.strict || restoredOwner(st, tc.saved[0], tc.saved[1], true) != tc.mapped {
			t.Fatal(tc.name)
		}
	}
}

// foreignOwner turns the fixture into the backup of another user.
func foreignOwner(c *restoreCatalog, serviceOwner bool) {
	uid, gid := uint32(os.Geteuid())+1, uint32(os.Getegid())+1
	c.ServiceOwner = serviceOwner
	c.Root.UID, c.Root.GID = &uid, &gid
	n := c.Entries["file"]
	n.UID, n.GID = &uid, &gid
	c.Entries["file"] = n
}

func TestForeignOwnerIsAcceptedOnlyForTheServiceUserAndNothingElse(t *testing.T) {
	ctx := context.Background()
	root, c := targetCatalogFixture(t)
	foreignOwner(c, false)
	if _, err := inspectRestoreTarget(ctx, root, c); err == nil {
		t.Fatal("foreign owner accepted without the rule")
	}
	foreignOwner(c, true)
	if _, err := inspectRestoreTarget(ctx, root, c); err != nil {
		t.Fatal(err)
	}
	if c.ownersChanged() != 2 {
		t.Fatal(c.ownersChanged())
	}
	for name, change := range map[string]func(*nativeTreeNode){
		"mode":      func(n *nativeTreeNode) { mode := *n.Mode ^ 0o040; n.Mode = &mode },
		"time":      func(n *nativeTreeNode) { at := n.ModTime.Add(time.Nanosecond); n.ModTime = &at },
		"size":      func(n *nativeTreeNode) { n.Size++ },
		"attribute": func(n *nativeTreeNode) { n.Attributes = append(n.Attributes, rootAttribute{"user.lost", []byte("x")}) },
		"type":      func(n *nativeTreeNode) { n.Type = "dir" },
	} {
		saved := c.Entries["file"]
		n := saved
		n.Attributes = append([]rootAttribute(nil), saved.Attributes...)
		change(&n)
		c.Entries["file"] = n
		if _, err := inspectRestoreTarget(ctx, root, c); err == nil {
			t.Fatal("deviation accepted:", name)
		}
		c.Entries["file"] = saved
	}
}

func TestSpecialModesOfAnotherOwnerAreClearedAndCounted(t *testing.T) {
	ctx := context.Background()
	chmod := func(root *os.Root, name string, mode uint32) {
		t.Helper()
		if err := unix.Chmod(root.Name()+"/"+name, mode); err != nil {
			t.Fatal(err)
		}
	}
	bits := func(root *os.Root, name string) uint32 {
		t.Helper()
		var st unix.Stat_t
		if err := unix.Lstat(root.Name()+"/"+name, &st); err != nil {
			t.Fatal(err)
		}
		return st.Mode & 0o7777
	}
	root, c := targetCatalogFixture(t)
	foreignOwner(c, true)
	perm, mode, file := uint32(0o750), os.FileMode(0o750), c.Entries["file"]
	file.Mode = &mode
	c.Entries["file"] = file
	c.addSpecial("file", 0o6000)
	chmod(root, "file", perm|0o6000)
	if _, err := inspectRestoreTarget(ctx, root, c); err != nil {
		t.Fatal(err)
	}
	if got := bits(root, "file"); got != perm {
		t.Fatalf("%o", got)
	}
	// A repeated check after a restart finds them cleared already.
	if _, err := inspectRestoreTarget(ctx, root, c); err != nil {
		t.Fatal(err)
	}
	// The service may not set the bits at all (RestrictSUIDSGID): the engine
	// then leaves the mode it created the file with. No other mode is repaired.
	chmod(root, "file", 0o600)
	if _, err := inspectRestoreTarget(ctx, root, c); err != nil || bits(root, "file") != perm {
		t.Fatalf("%v %o", err, bits(root, "file"))
	}
	chmod(root, "file", 0o640)
	if _, err := inspectRestoreTarget(ctx, root, c); err == nil || bits(root, "file") != 0o640 {
		t.Fatal("foreign mode accepted or repaired", err)
	}
	c.Special = nil
	chmod(root, "file", 0o600)
	if _, err := inspectRestoreTarget(ctx, root, c); err == nil || bits(root, "file") != 0o600 {
		t.Fatal("mode of an ordinary file repaired", err)
	}
	// Bits that were not saved are a deviation and are not repaired.
	c.Special = map[string]uint32{"file": 0o2000}
	chmod(root, "file", perm|0o4000)
	if _, err := inspectRestoreTarget(ctx, root, c); err == nil || bits(root, "file") != perm|0o4000 {
		t.Fatal("unexpected setuid bit accepted or removed", err)
	}
	c.Special = nil
	if _, err := inspectRestoreTarget(ctx, root, c); err == nil {
		t.Fatal("unexpected setuid bit accepted")
	}
	// Without the rule nothing is cleared.
	c.Special, c.ServiceOwner = map[string]uint32{"file": 0o4000}, false
	if clearSpecialModes(ctx, root, c) == nil || bits(root, "file") != perm|0o4000 {
		t.Fatal("bit cleared without the rule")
	}
}

func TestCatalogTakesSpecialModesOnlyForAnotherOwner(t *testing.T) {
	root := catalogNode("root", "dir")
	shared := os.ModeDir | os.ModeSetgid | 0o770
	root.Mode = &shared
	program := catalogNode("program", "file")
	setuid := os.ModeSetuid | 0o755
	program.Mode = &setuid
	load := func(string) ([]byte, error) { return catalogJSON(t, program), nil }
	if _, err := buildRestoreCatalog(context.Background(), root, load); err == nil {
		t.Fatal("special modes accepted without the rule")
	}
	c, err := buildOwnedRestoreCatalog(context.Background(), root, true, load)
	if err != nil || len(c.Special) != 2 || c.Special["."] != 0o2000 || c.Special["program"] != 0o4000 || *c.Entries["program"].Mode != fs.FileMode(0o755) || *root.Mode != shared {
		t.Fatal(c, err)
	}
	selected, err := selectRestoreCatalog(context.Background(), c, []string{"program"})
	if err != nil || len(selected.Special) != 2 || !selected.ServiceOwner {
		t.Fatal(selected, err)
	}
	// An ordinary catalog keeps its digest: older records stay readable.
	plain := catalogNode("root", "dir")
	empty := func(string) ([]byte, error) { return catalogJSON(t), nil }
	a, errA := buildRestoreCatalog(context.Background(), plain, empty)
	b, errB := buildOwnedRestoreCatalog(context.Background(), plain, true, empty)
	if errA != nil || errB != nil || objectDigest(a) != objectDigest(b) {
		t.Fatal(errA, errB)
	}
}

func TestRootMetadataOfAnotherOwner(t *testing.T) {
	root, c := targetCatalogFixture(t)
	f, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	foreignOwner(c, true)
	n, err := requiredNodeMetadata(c.Root)
	if err != nil {
		t.Fatal(err)
	}
	if applyOwnedRootMetadata(f, n, false) == nil {
		t.Fatal("foreign owner accepted without the rule")
	}
	if err := applyOwnedRootMetadata(f, n, true); err != nil {
		t.Fatal(err)
	}
}

func TestCompletionRecordsTheOwnerDeviation(t *testing.T) {
	s, p, r, c, v, done := completionFixture()
	done.ServiceOwner, done.OwnersChanged = true, 1
	raw, _ := json.Marshal(done)
	got, err := decodeRestoreCompletion(raw, s, p, r, c, v)
	if err != nil || got != done {
		t.Fatal(got, err)
	}
	receipt := projectRestoreReceipt(restoreEvidence{completion: &got, check: c, verification: v})
	if !receipt.ServiceOwner || receipt.OwnersChanged != 1 {
		t.Fatal(receipt)
	}
	for name, change := range map[string]func(*restoreCompletionRecord){
		"count without the rule": func(d *restoreCompletionRecord) { d.ServiceOwner = false },
		"more than all entries":  func(d *restoreCompletionRecord) { d.OwnersChanged = c.Entries + 2 },
		"negative":               func(d *restoreCompletionRecord) { d.ModesCleared = -1 },
	} {
		d := done
		change(&d)
		raw, _ := json.Marshal(d)
		if _, err := decodeRestoreCompletion(raw, s, p, r, c, v); err == nil {
			t.Fatal("accepted:", name)
		}
	}
	explicit := strings.Replace(string(raw), `"owners_changed":1`, `"owners_changed":0`, 1)
	if _, err := decodeRestoreCompletion([]byte(explicit), s, p, r, c, v); err == nil {
		t.Fatal("second spelling of the same record accepted")
	}
}
