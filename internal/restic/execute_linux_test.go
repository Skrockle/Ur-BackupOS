//go:build linux

package restic

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/testsupport"
)

func TestNativeDescriptorHelper(t *testing.T) {
	if os.Getenv("URBACKUPOS_DESCRIPTOR_HELPER") != "1" {
		return
	}
	if os.Getenv("URBACKUPOS_PARENT_CANARY") != "" {
		os.Exit(10)
	}
	secret := os.NewFile(4, "password-pipe")
	defer secret.Close()
	b, e := io.ReadAll(io.LimitReader(secret, 1025))
	if e != nil || !bytes.Equal(b, []byte("synthetic-pipe-marker\n")) {
		os.Exit(11)
	}
	clear(b)
	guard := os.NewFile(5, "inherited-guard")
	defer guard.Close()
	if _, e = guard.Stat(); e != nil {
		os.Exit(12)
	}
	os.Stdout.Write([]byte("ready\n"))
	io.Copy(io.Discard, os.Stdin)
}
func TestNativeCommandProtectsDescriptorsEnvironmentAndProcessGroup(t *testing.T) {
	dir := testsupport.TempDir(t)
	if e := os.Mkdir(filepath.Join(dir, "tmp"), 0o700); e != nil {
		t.Fatal(e)
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	guard, e := privatefs.Lock(root, "process.lock")
	if e != nil {
		t.Fatal(e)
	}
	defer guard.Close()
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	binary, e := os.Open(executable)
	if e != nil {
		t.Fatal(e)
	}
	defer binary.Close()
	passRead, passWrite, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	defer passRead.Close()
	passWrite.Write([]byte("synthetic-pipe-marker\n"))
	passWrite.Close()
	stdin, writer, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	defer stdin.Close()
	defer writer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	t.Setenv("URBACKUPOS_PARENT_CANARY", "must-not-reach-child")
	cmd, e := platformCommand(ctx, binary, passRead, guard, dir, []string{"-test.run=^TestNativeDescriptorHelper$"})
	if e != nil {
		t.Fatal(e)
	}
	cmd.Env = append(cmd.Env, "URBACKUPOS_DESCRIPTOR_HELPER=1")
	cmd.Stdin = stdin
	output, e := cmd.StdoutPipe()
	if e != nil {
		t.Fatal(e)
	}
	if e = cmd.Start(); e != nil {
		t.Fatal(e)
	}
	finished := make(chan struct{})
	var waitErr error
	go func() { waitErr = cmd.Wait(); close(finished) }()
	defer func() {
		cancel()
		select {
		case <-finished:
		case <-time.After(5 * time.Second):
			t.Error("native helper cleanup did not finish")
		}
	}()
	ready := make(chan []byte, 1)
	go func() {
		b := make([]byte, 6)
		_, e := io.ReadFull(output, b)
		if e != nil {
			ready <- nil
		} else {
			ready <- b
		}
	}()
	select {
	case b := <-ready:
		if string(b) != "ready\n" {
			t.Fatal("descriptor helper failed")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("helper did not start")
	}
	// Release only the parent's descriptor: the actual child must still retain
	// its inherited flock. No separate execution can acquire this runtime yet.
	if e = guard.Close(); e != nil {
		t.Fatal(e)
	}
	if competing, e := privatefs.Lock(root, "process.lock"); e == nil {
		competing.Close()
		t.Fatal("child did not inherit ownership guard")
	}
	cancel()
	select {
	case <-finished:
		if waitErr == nil {
			t.Fatal("cancelled process reported success")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("native process did not stop")
	}
	if !platformQuiet(cmd.Process.Pid) {
		t.Fatal("process group still active")
	}
	next, e := privatefs.Lock(root, "process.lock")
	if e != nil {
		t.Fatal("quiescent child retained guard", e)
	}
	next.Close()
}
func TestNativeBinaryPinRejectsUnrecognizedProgram(t *testing.T) {
	path := filepath.Join(testsupport.TempDir(t), "fake-engine")
	if e := os.WriteFile(path, []byte("unrecognized program"), 0o700); e != nil {
		t.Fatal(e)
	}
	if engine, e := openEngine(path, engines[0].Digest, filepath.Dir(path), nil); e == nil {
		engine.binary.Close()
		t.Fatal("unrecognized executable admitted")
	}
}
