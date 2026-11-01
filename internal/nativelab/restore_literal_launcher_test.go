//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/sourceexec"
)

func TestNativeLiteralV2RestoreLauncherWithoutOriginal(t *testing.T) {
	if os.Getenv("URBACKUPOS_NATIVE_RESTORE_LITERAL_V2") != "1" {
		t.Skip("explicit freshly pinned literal-v2 helper qualification required")
	}
	for _, key := range []string{"URBACKUPOS_NATIVE_RESTIC_BIN", "URBACKUPOS_NATIVE_LAB_PARENT", "URBACKUPOS_NATIVE_SOURCE_EXEC_BIN", "URBACKUPOS_NATIVE_SOURCE_EXEC_SHA256"} {
		if os.Getenv(key) == "" {
			t.Fatal("literal-v2 opt-in requires all explicit native pins and private lab parent")
		}
	}
	f := newSourceLauncher(t)
	root := f.plan.Profile.Root
	for _, dir := range []string{"pick[1]*?", "pick11xx"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0o750); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{"pick[1]*?/data": "selected directory", "pick11xx/data": "unselected similar directory", "!file[2]*?.txt": "selected literal file", "!file22xx.txt": "unselected similar file", "hard-a": "selected hardlink"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(content), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(filepath.Join(root, "hard-a"), filepath.Join(root, "hard-b")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside", filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	original, err := manifest(root)
	if err != nil {
		t.Fatal(err)
	}
	paths := []string{"!file[2]*?.txt", "hard-a", "link", "pick[1]*?"}
	want := map[string]fileProof{}
	for name, proof := range original {
		for _, choice := range paths {
			if name == choice || strings.HasPrefix(name, choice+"/") {
				want[name] = proof
			}
		}
	}
	point, err := parseSummary(f.l.run(t, 0, "backup", "--", root))
	if err != nil {
		t.Fatal(err)
	}
	before, err := manifest(f.l.repo)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.l.root, "literal-v2-target")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	plan, targetFD := restoreFixturePlan(t, f, point.SnapshotID, target)
	plan.Format, plan.Paths = 2, paths
	if err := os.Rename(root, root+"-absent"); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	c, control, done := f.command(t, func(cmd *exec.Cmd) {
		cmd.Args[1] = "restore-owned"
		cmd.ExtraFiles[3] = targetFD
		cmd.ExtraFiles = append(cmd.ExtraFiles, w)
	})
	w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	feedDone := make(chan error, 1)
	go func() {
		feedDone <- sourceexec.FeedRestore(ctx, control, plan, func() (agentwire.Offer, error) { return plan.Offer, nil })
	}()
	launcherWait(t, done, 0)
	cancel()
	<-feedDone
	if bytes.Contains(c.out.Bytes(), bytes.TrimSpace(f.l.password)) || bytes.Contains(c.stderr.Bytes(), bytes.TrimSpace(f.l.password)) {
		t.Fatal("secret in helper output")
	}
	data, err := io.ReadAll(io.LimitReader(r, sourceexec.MaxReceiptBytes+1))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := sourceexec.DecodeReceipt(data, plan.Offer.ExecutionID, 0)
	if err != nil || !receipt.Started || !receipt.Quiescent {
		t.Fatal("literal helper process receipt missing", err)
	}
	got, err := manifest(target)
	if err != nil || !reflect.DeepEqual(want, got) {
		t.Fatal("literal helper restored wrong content/metadata or siblings", err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(filepath.Join(target, "hard-a"), &st); err != nil || st.Nlink != 1 {
		t.Fatal("unselected hardlink alias restored")
	}
	after, err := manifest(f.l.repo)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("literal restore changed repository", err)
	}
	f.l.run(t, 0, "check", "--read-data")
	t.Logf("actual newly pinned format-2 helper restored %d exact literal selection entries without original, siblings excluded, partial hardlink/symlink retained, repository unchanged; process facts only, no controller commit", len(got))
}
