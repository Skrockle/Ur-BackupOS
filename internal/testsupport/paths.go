// Package testsupport constructs canonical paths for isolated test fixtures.
// Product path/alias checks must remain strict; normalize only test-created roots.
package testsupport

import (
	"path/filepath"
	"testing"
)

func CanonicalPath(t testing.TB, path string) string {
	t.Helper()
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatalf("canonical test fixture: %v", err)
	}
	return canonical
}
func TempDir(t testing.TB) string {
	t.Helper()
	return CanonicalPath(t, t.TempDir())
}
