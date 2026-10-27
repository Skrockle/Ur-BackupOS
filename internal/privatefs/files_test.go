package privatefs

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
)

func native(t *testing.T) {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native file protection unqualified")
	}
}

func TestBundlePublication(t *testing.T) {
	native(t)
	dir := filepath.Join(t.TempDir(), "bundle")
	files := map[string][]byte{"secret.age": []byte("synthetic ciphertext")}
	if err := CreateBundle(dir, "test-v1", files); err != nil {
		t.Fatal(err)
	}
	got, err := ReadBundle(dir, "test-v1", []string{"secret.age"})
	if err != nil || !bytes.Equal(got["secret.age"], files["secret.age"]) {
		t.Fatal("bundle round trip", err)
	}
	if err := CreateBundle(dir, "test-v1", files); err == nil {
		t.Fatal("overwrote existing bundle")
	}
	for _, p := range []string{dir, filepath.Join(dir, "secret.age"), filepath.Join(dir, ".complete")} {
		st, err := os.Stat(p)
		if err != nil || st.Mode().Perm()&0077 != 0 {
			t.Fatal("permissions", p, err)
		}
	}
	if _, err := ReadBundle(dir, "other-v1", []string{"secret.age"}); err == nil {
		t.Fatal("wrong bundle kind")
	}
	if err := os.Remove(filepath.Join(dir, ".complete")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBundle(dir, "test-v1", []string{"secret.age"}); err == nil {
		t.Fatal("accepted interrupted publication")
	}
	if err := CreateBundle(filepath.Join(t.TempDir(), "bad"), "test-v1", map[string][]byte{"../escape": []byte("x")}); err == nil {
		t.Fatal("accepted traversal")
	}
}

func TestPrivateReadProtection(t *testing.T) {
	native(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "key")
	if err := os.WriteFile(path, []byte("synthetic"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPrivate(path, 8); err == nil {
		t.Fatal("size limit")
	}
	if _, err := ReadPrivate(path, 16); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPrivate(link, 16); err == nil {
		t.Fatal("accepted symlink")
	}
	if err := os.Link(path, filepath.Join(dir, "hard")); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPrivate(path, 16); err == nil {
		t.Fatal("accepted hardlink")
	}
	if err := os.Remove(filepath.Join(dir, "hard")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPrivate(path, 16); err == nil {
		t.Fatal("accepted public key file")
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	if _, err := ReadPrivate(path, 16); err == nil {
		t.Fatal("accepted untrusted ancestor")
	}
}

func TestUnsupportedPlatform(t *testing.T) {
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		t.Skip("qualified POSIX")
	}
	dir := filepath.Join(t.TempDir(), "bundle")
	if err := CreateBundle(dir, "test-v1", map[string][]byte{"key": []byte("x")}); err == nil {
		t.Fatal("unqualified file creation")
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("created output on unsupported platform")
	}
}

func TestBundleConcurrentCreationAndPartialMembers(t *testing.T) {
	native(t)
	path := filepath.Join(t.TempDir(), "bundle")
	var wg sync.WaitGroup
	results := make(chan error, 12)
	for i := 0; i < 12; i++ {
		wg.Go(func() { results <- CreateBundle(path, "test-v1", map[string][]byte{"key": []byte("synthetic")}) })
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatal("concurrent creators", successes)
	}
	if _, err := ReadBundle(path, "test-v1", []string{"key"}); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(path, "key")
	if err := os.Remove(key); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBundle(path, "test-v1", []string{"key"}); err == nil {
		t.Fatal("missing member accepted despite marker")
	}
	if err := os.Symlink(filepath.Join(path, ".complete"), key); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBundle(path, "test-v1", []string{"key"}); err == nil {
		t.Fatal("linked member accepted")
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(path, alias); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBundle(alias, "test-v1", []string{"key"}); err == nil {
		t.Fatal("linked bundle accepted")
	}
}

func TestFailedFlushRetainsIncompleteBundle(t *testing.T) {
	native(t)
	path := filepath.Join(t.TempDir(), "interrupted")
	files := map[string][]byte{"key.age": []byte("synthetic ciphertext")}
	err := createBundle(path, "test-v1", files, func(string) error { return errors.New("simulated failed storage flush") })
	if err == nil {
		t.Fatal("failed durability reported success")
	}
	if _, err := os.Stat(filepath.Join(path, "key.age")); err != nil {
		t.Fatal("discarded partial output", err)
	}
	if _, err := os.Lstat(filepath.Join(path, ".complete")); !os.IsNotExist(err) {
		t.Fatal("published marker before confirmed member flush")
	}
	if _, err := ReadBundle(path, "test-v1", []string{"key.age"}); err == nil {
		t.Fatal("restart accepted incomplete bundle")
	}
	if err := CreateBundle(path, "test-v1", files); err == nil {
		t.Fatal("retry overwrote uncertain output")
	}
}

func TestRecoveryBoundsDoNotRelaxOrdinaryKeyBundles(t *testing.T) {
	native(t)
	data := bytes.Repeat([]byte("x"), 96<<10)
	path := filepath.Join(t.TempDir(), "large")
	if err := CreateBundle(path, "test-v1", map[string][]byte{"large": data}); err == nil {
		t.Fatal("normal bundle size relaxed")
	}
	if err := CreateBoundedBundle(path, "test-v1", map[string][]byte{"large": data}, 128<<10); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadBundle(path, "test-v1", []string{"large"}); err == nil {
		t.Fatal("normal key loader accepted recovery size")
	}
	if got, err := ReadBoundedBundle(path, "test-v1", []string{"large"}, 128<<10); err != nil || !bytes.Equal(got["large"], data) {
		t.Fatal("explicit bounded recovery read", err)
	}
	if _, err := ReadPrivate(filepath.Join(path, "large"), maxBoundedFile+1); err == nil {
		t.Fatal("unbounded private file read")
	}
}
