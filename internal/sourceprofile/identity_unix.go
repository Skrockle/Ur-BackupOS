//go:build linux || darwin

package sourceprofile

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"runtime"
	"syscall"
)

// directoryIdentity detects a changed native directory across process restarts.
// Device/inode identity is not a substitute for qualified filesystem UUID,
// mount or snapshot identity; ambiguity must remain blocked by later admission.
func directoryIdentity(info os.FileInfo) (string, error) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || !info.IsDir() {
		return "", ErrProfile
	}
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s:%d:%d", runtime.GOOS, stat.Dev, stat.Ino)))
	return hex.EncodeToString(sum[:]), nil
}
