//go:build linux && amd64

package restic

import (
	"bytes"
	"context"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"testing"
	"time"
	"ur-backupos/internal/testsupport"
)

func targetCatalogFixture(t *testing.T) (*os.Root, *restoreCatalog) {
	t.Helper()
	dir := testsupport.TempDir(t)
	if err := os.WriteFile(filepath.Join(dir, "file"), []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	n := catalogNode("file", "file")
	n.Size = 7
	if err := root.Chtimes("file", *n.AccessTime, *n.ModTime); err != nil {
		t.Fatal(err)
	}
	f, err := root.Open("file")
	if err != nil {
		t.Fatal(err)
	}
	attrs, err := rootXattrs(int(f.Fd()))
	var owner unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &owner); err != nil {
		t.Fatal(err)
	}
	uid, gid := owner.Uid, owner.Gid
	n.UID = &uid
	n.GID = &gid
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range attrs {
		n.Attributes = append(n.Attributes, rootAttribute{name, value})
	}
	r := catalogNode("root", "dir")
	r.UID = &uid
	r.GID = &gid
	info, err := root.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	mode := info.Mode()
	r.Mode = &mode
	if err := root.Chtimes(".", *r.AccessTime, *r.ModTime); err != nil {
		t.Fatal(err)
	}
	f, err = root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	attrs, err = rootXattrs(int(f.Fd()))
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range attrs {
		r.Attributes = append(r.Attributes, rootAttribute{name, value})
	}
	return root, &restoreCatalog{Root: r, Entries: map[string]nativeTreeNode{"file": n}, Files: 1, Bytes: 7}
}

func TestRestoreTargetReadsNoAtimeAndRefusesChangedContents(t *testing.T) {
	root, c := targetCatalogFixture(t)
	state, err := inspectRestoreTarget(context.Background(), root, c)
	if err != nil {
		t.Fatal(err)
	}
	n := c.Entries["file"]
	if _, err := compareRestoreFile(context.Background(), root, "file", n, bytes.NewReader([]byte("content")), state); err != nil {
		t.Fatal(err)
	}
	f, err := root.Open("file")
	if err != nil {
		t.Fatal(err)
	}
	var st unix.Stat_t
	err = unix.Fstat(int(f.Fd()), &st)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if st.Atim.Sec != n.AccessTime.Unix() || st.Atim.Nsec != int64(n.AccessTime.Nanosecond()) {
		t.Fatal("own verifier changed atime")
	}
	if _, err := compareRestoreFile(context.Background(), root, "file", n, bytes.NewReader([]byte("changed")), state); err == nil {
		t.Fatal("same-size changed expected content accepted")
	}
}

func TestRestoreTargetInventoriesRejectExtraMissingAliasAndSymlink(t *testing.T) {
	for _, kind := range []string{"extra", "missing", "symlink", "merged-files", "split-hardlink", "external-hardlink"} {
		t.Run(kind, func(t *testing.T) {
			root, c := targetCatalogFixture(t)
			switch kind {
			case "extra":
				if err := root.WriteFile("extra", []byte("extra"), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing":
				if err := root.Remove("file"); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if err := root.Remove("file"); err != nil {
					t.Fatal(err)
				}
				if err := root.Symlink("/etc/passwd", "file"); err != nil {
					t.Fatal(err)
				}
			case "merged-files", "split-hardlink":
				n := c.Entries["file"]
				other := n
				other.Name = "other"
				if kind == "merged-files" {
					if err := root.Link("file", "other"); err != nil {
						t.Fatal(err)
					}
					other.Inode++
				} else {
					n.Links = 2
					n.DeviceID = 1
					other.Links = 2
					other.DeviceID = 1
					c.Entries["file"] = n
					if err := root.WriteFile("other", []byte("content"), 0600); err != nil {
						t.Fatal(err)
					}
					if err := root.Chtimes("other", *n.AccessTime, *n.ModTime); err != nil {
						t.Fatal(err)
					}
				}
				c.Entries["other"] = other
				c.Files++
				c.Bytes += 7
			case "external-hardlink":
				if err := os.Link(filepath.Join(root.Name(), "file"), filepath.Join(testsupport.TempDir(t), "outside")); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := inspectRestoreTarget(context.Background(), root, c); err == nil {
				t.Fatal("invalid target inventory accepted")
			}
		})
	}
}

func TestRestoreTargetCompletesTimesAcrossHardlinksWithoutTouchingLinkTarget(t *testing.T) {
	root, c := targetCatalogFixture(t)
	n := c.Entries["file"]
	n.Links = 2
	n.DeviceID = 1
	c.Entries["file"] = n
	other := n
	other.Name = "other"
	c.Entries["other"] = other
	c.Files++
	c.Bytes += 7
	if err := root.Link("file", "other"); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(testsupport.TempDir(t), "canary")
	if err := os.WriteFile(outside, []byte("never read or modified"), 0600); err != nil {
		t.Fatal(err)
	}
	canary, err := os.Open(outside)
	if err != nil {
		t.Fatal(err)
	}
	defer canary.Close()
	var before unix.Stat_t
	if err := unix.Fstat(int(canary.Fd()), &before); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink(outside, "link"); err != nil {
		t.Fatal(err)
	}
	link := catalogNode("link", "symlink")
	link.UID = n.UID
	link.GID = n.GID
	link.LinkTarget = outside
	parent, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	times := []unix.Timespec{{Sec: link.AccessTime.Unix(), Nsec: int64(link.AccessTime.Nanosecond())}, {Sec: link.ModTime.Unix(), Nsec: int64(link.ModTime.Nanosecond())}}
	err = unix.UtimesNanoAt(int(parent.Fd()), "link", times, unix.AT_SYMLINK_NOFOLLOW)
	parent.Close()
	if err != nil {
		t.Fatal(err)
	}
	file, err := restoreOpenNode(root, "link", link)
	if err != nil {
		t.Fatal(err)
	}
	var linkStat unix.Stat_t
	err = unix.Fstat(int(file.Fd()), &linkStat)
	file.Close()
	if err != nil {
		t.Fatal(err)
	}
	attrs, err := restoreLinkXattrs(root, "link", linkStat)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range attrs {
		link.Attributes = append(link.Attributes, rootAttribute{name, value})
	}
	c.Entries["link"] = link
	if err := root.Chtimes(".", *c.Root.AccessTime, *c.Root.ModTime); err != nil {
		t.Fatal(err)
	}
	if err := root.Chtimes("file", time.Now(), *n.ModTime); err != nil {
		t.Fatal(err)
	}
	state, err := inspectRestoreTarget(context.Background(), root, c)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate atime changed by the native verifier, after complete data checks.
	if err := normalizeRestoreTargetTimes(context.Background(), root, c, state); err != nil {
		t.Fatal("hardlink/symlink time completion failed", err)
	}
	var after unix.Stat_t
	if err := unix.Fstat(int(canary.Fd()), &after); err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Fatal("symlink target was read or modified")
	}
	file, err = restoreOpenNode(root, "link", link)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if err := unix.Fstat(int(file.Fd()), &linkStat); err != nil {
		t.Fatal(err)
	}
	if linkStat.Atim != times[0] || linkStat.Mtim != times[1] {
		t.Fatal("symlink times differ")
	}
}

// The host policy labels every restored node; the foreign label of the client
// original is not compared, any other attribute difference still fails.
func TestRestoreTargetIgnoresForeignHostLabelOnly(t *testing.T) {
	root, c := targetCatalogFixture(t)
	n := c.Entries["file"]
	n.Attributes = append(append([]rootAttribute(nil), n.Attributes...), rootAttribute{hostLabelAttribute, []byte("unconfined_u:object_r:foreign_t:s0")})
	c.Entries["file"] = n
	if _, err := inspectRestoreTarget(context.Background(), root, c); err != nil {
		t.Fatal("foreign host label refused:", err)
	}
	n.Attributes = append(n.Attributes, rootAttribute{"user.unexpected", []byte("x")})
	c.Entries["file"] = n
	if _, err := inspectRestoreTarget(context.Background(), root, c); err == nil {
		t.Fatal("missing user attribute accepted")
	}
}
