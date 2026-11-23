//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
	"ur-backupos/internal/agentrun"
	"ur-backupos/internal/sourceprofile"
)

func TestNativeAgentStartRejectsChangedProfile(t *testing.T) {
	f := newSourceLauncher(t)
	launcherPath := os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN")
	protected := []string{f.l.repo, f.directory, launcherPath, f.l.bin}
	l := agentrun.NativeLauncher{LauncherPath: launcherPath, LauncherSHA256: os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_SHA256"), EnginePath: f.l.bin, ProfileDir: f.profileDir, Protected: protected, RepositoryPath: f.l.repo, RuntimeDir: f.directory}
	plan, err := l.Prepare(f.plan.Binding)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.profileDir, "profile.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old, replacement := []byte(`"cache"`), []byte(`"cache-copy"`)
	if bytes.Count(data, old) != 1 {
		t.Fatal("profile fixture mismatch")
	}
	if err = os.WriteFile(path, bytes.Replace(data, old, replacement, 1), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := sourceprofile.Open(f.profileDir, f.plan.Binding, protected)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	changed, err := h.Profile()
	if err != nil {
		t.Fatal(err)
	}
	if changed.Root != plan.Profile.Root || len(changed.ExcludePaths) != 1 || changed.ExcludePaths[0] != "cache-copy" {
		t.Fatal("profile mutation not effective")
	}
	if err = f.guard.Close(); err != nil {
		t.Fatal(err)
	}
	pw, pwWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pwWrite.Close()
	ctl, ctlWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer ctlWrite.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	execution, err := l.Start(ctx, plan, pw, ctl)
	if err == nil {
		ctlWrite.Close()
		pwWrite.Close()
		execution.Wait()
		t.Fatal("launcher process started after source profile exclusion changed")
	}
	if !errors.Is(err, agentrun.ErrRefused) {
		t.Fatalf("profile change: unexpected error: %v", err)
	}
}

func TestNativeAgentStartAcceptsUnchangedProfile(t *testing.T) {
	f := newSourceLauncher(t)
	launcherPath := os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_BIN")
	protected := []string{f.l.repo, f.directory, launcherPath, f.l.bin}
	l := agentrun.NativeLauncher{LauncherPath: launcherPath, LauncherSHA256: os.Getenv("URBACKUPOS_NATIVE_SOURCE_EXEC_SHA256"), EnginePath: f.l.bin, ProfileDir: f.profileDir, Protected: protected, RepositoryPath: f.l.repo, RuntimeDir: f.directory}
	plan, err := l.Prepare(f.plan.Binding)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.guard.Close(); err != nil {
		t.Fatal(err)
	}
	pw, pwWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pwWrite.Close()
	ctl, ctlWrite, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer ctlWrite.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	execution, err := l.Start(ctx, plan, pw, ctl)
	if err != nil {
		t.Fatal("unchanged profile rejected:", err)
	}
	ctlWrite.Close()
	pwWrite.Close()
	execution.Wait() // no feed: only launcher creation is under test
}
