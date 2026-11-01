package testsupport

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestTempDirUnderAliasedSystemTemporaryRoot(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix TMPDIR alias; Windows uses TEMP")
	}
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(base, "alias")
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", alias)
	t.Run("fresh-fixture", func(t *testing.T) {
		root := TempDir(t)
		canonicalReal := CanonicalPath(t, real)
		if !strings.HasPrefix(root, canonicalReal+string(filepath.Separator)) {
			t.Fatal("test fixture did not resolve temporary-directory alias", root)
		}
		if root != CanonicalPath(t, root) {
			t.Fatal("fixture is not canonical")
		}
	})
}
