//go:build linux && amd64

package restic

import (
	"crypto/sha256"
	"encoding/hex"
	"golang.org/x/sys/unix"
	"os"
	"path/filepath"
	"testing"
	"ur-backupos/internal/sourceguard"
	"ur-backupos/internal/testsupport"
)

func TestSourceScratchGuardSurvivesOwnerCloseWhileInherited(t *testing.T) {
	if _, err := sourceguard.ABI(); err != nil {
		t.Skip("qualified Landlock ABI required")
	}
	base := testsupport.TempDir(t)
	binary := filepath.Join(base, "synthetic-binary")
	data := []byte("metadata-only synthetic binary; never executed")
	if err := os.WriteFile(binary, data, 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	cfg := Config{SourceProcess: &SourceProcessConfig{Binary: binary, SHA256: hex.EncodeToString(sum[:]), ScratchDirectory: filepath.Join(base, "scratch"), MaximumMillis: 1000}}
	owner, err := openSourceProcess(cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	fd, err := unix.Dup(int(owner.guard.Fd()))
	if err != nil {
		owner.close()
		t.Fatal(err)
	}
	inherited := os.NewFile(uintptr(fd), "synthetic-inherited-scratch-guard")
	defer inherited.Close()
	if err = owner.close(); err != nil {
		t.Fatal(err)
	}
	if again, err := openSourceProcess(cfg, false); err == nil {
		again.close()
		t.Fatal("owner restart ignored inherited guard")
	}
	inherited.Close()
	again, err := openSourceProcess(cfg, false)
	if err != nil {
		t.Fatal("completed inherited lifetime did not release guard", err)
	}
	again.close()
}
