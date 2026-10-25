//go:build darwin || linux

package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestNamedPipeIsRejectedWithoutWaitingForWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input.fifo")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		var out, diagnostics bytes.Buffer
		done <- Run([]string{"storage-plan", path}, &out, &diagnostics)
	}()
	select {
	case code := <-done:
		if code != 1 {
			t.Fatalf("non-regular input exit=%d", code)
		}
	case <-time.After(500 * time.Millisecond):
		// Release the old blocking reader so a failing test leaves no goroutine behind.
		writer, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if err == nil {
			writer.Close()
		}
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("named-pipe reader did not terminate after cleanup")
		}
		t.Fatal("regular-file validation blocked waiting for a FIFO writer")
	}
}
