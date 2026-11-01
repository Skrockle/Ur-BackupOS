//go:build linux && amd64

package processwatch

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/nativeexec"
)

func TestMonitorChild(t *testing.T) {
	mode := os.Getenv("URBACKUPOS_MONITOR_CHILD")
	if mode == "" {
		t.Skip("dedicated synthetic monitor child")
	}
	if mode == "wait" {
		time.Sleep(10 * time.Second)
	}
}
func TestMonitorConfirmsNativeWaitAndQuiescence(t *testing.T) {
	for _, mode := range []string{"success", "eof", "lease", "bad-heartbeat"} {
		t.Run(mode, func(t *testing.T) {
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			binary, err := os.Open(executable)
			if err != nil {
				t.Fatal(err)
			}
			defer binary.Close()
			null, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			defer null.Close()
			operation, cancel := context.WithCancel(context.Background())
			defer cancel()
			scratch := t.TempDir()
			if err := os.Mkdir(filepath.Join(scratch, "tmp"), 0700); err != nil {
				t.Fatal(err)
			}
			worker, err := nativeexec.Command(operation, binary, []*os.File{null}, scratch, []string{"-test.run=^TestMonitorChild$"})
			if err != nil {
				t.Fatal(err)
			}
			child := "wait"
			if mode == "success" {
				child = "success"
			}
			worker.Env = append(worker.Env, "URBACKUPOS_MONITOR_CHILD="+child)
			var diagnostic bytes.Buffer
			worker.Stdout = &diagnostic
			worker.Stderr = &diagnostic
			stream := make(chan Frame, 1)
			now := time.Now()
			lease := now.Add(4 * time.Second)
			if mode == "lease" {
				lease = now.Add(100 * time.Millisecond)
			}
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			receipt := Run(context.Background(), worker, cancel, stream, Limits{ExecutionID: strings.Repeat("a", 32), Started: now, LeaseUntil: lease, MaximumMillis: 4000}, func() {
				if mode == "eof" {
					close(stream)
				}
				if mode == "bad-heartbeat" {
					stream <- Frame{Data: []byte(`{"format":1,"execution_id":"foreign"}`)}
				}
			})
			if !receipt.Started || !receipt.Quiescent || worker.ProcessState == nil {
				t.Fatal("native child lacked wait/quiescence", receipt)
			}
			want := 125
			if mode == "success" {
				want = 0
			}
			if receipt.Exit != want {
				t.Fatalf("wrong supervised result %v: %s", receipt, diagnostic.String())
			}
		})
	}
}
