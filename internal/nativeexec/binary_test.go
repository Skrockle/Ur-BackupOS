package nativeexec

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestHeldBinaryVerificationPreservesOffsetAndRejectsWritableCapability(t *testing.T) {
	if !Supported() {
		t.Skip("native binary profile unsupported")
	}
	path := filepath.Join(t.TempDir(), "program")
	content := []byte("synthetic-program-bytes")
	if e := os.WriteFile(path, content, 0o700); e != nil {
		t.Fatal(e)
	}
	digest := sha256.Sum256(content)
	expected := hex.EncodeToString(digest[:])
	file, e := OpenBinary(path, expected)
	if e != nil {
		t.Fatal(e)
	}
	defer file.Close()
	if _, e = file.Seek(5, io.SeekStart); e != nil {
		t.Fatal(e)
	}
	var group sync.WaitGroup
	for range 8 {
		group.Go(func() {
			if VerifyBinary(file, expected) != nil {
				t.Error("concurrent held binary verification failed")
			}
		})
	}
	group.Wait()
	if offset, e := file.Seek(0, io.SeekCurrent); e != nil || offset != 5 {
		t.Fatal("verification mutated shared descriptor offset", offset, e)
	}
	writable, e := os.OpenFile(path, os.O_RDWR, 0)
	if e != nil {
		t.Fatal(e)
	}
	defer writable.Close()
	if VerifyBinary(writable, expected) == nil {
		t.Fatal("writable executable capability accepted")
	}
	if e = os.WriteFile(path, []byte("changed-program"), 0o700); e != nil {
		t.Fatal(e)
	}
	if VerifyBinary(file, expected) == nil {
		t.Fatal("changed held binary accepted")
	}
}
