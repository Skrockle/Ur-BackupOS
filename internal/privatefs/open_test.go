package privatefs

import (
	"os"
	"path/filepath"
	"testing"
)

func TestOpenPrivateKeepsCheckedDescriptorAndRejectsUnsafeLeaf(t *testing.T) {
	native(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "engine")
	if e := os.WriteFile(path, []byte("trusted"), 0o700); e != nil {
		t.Fatal(e)
	}
	f, e := OpenPrivate(path, 64)
	if e != nil {
		t.Fatal(e)
	}
	defer f.Close()
	if e = os.Rename(path, path+"-original"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, []byte("replacement"), 0o700); e != nil {
		t.Fatal(e)
	}
	b := make([]byte, 7)
	if _, e = f.Read(b); e != nil || string(b) != "trusted" {
		t.Fatal("descriptor changed under path replacement", e)
	}
	if _, e = OpenPrivate(path, 1); e == nil {
		t.Fatal("oversized executable accepted")
	}
	link := filepath.Join(dir, "link")
	if e = os.Symlink(path, link); e != nil {
		t.Fatal(e)
	}
	if f, e := OpenPrivate(link, 64); e == nil {
		f.Close()
		t.Fatal("executable leaf symlink accepted")
	}
	if e = os.Chmod(path, 0o755); e != nil {
		t.Fatal(e)
	}
	if f, e := OpenPrivate(path, 64); e == nil {
		f.Close()
		t.Fatal("publicly readable executable accepted for private profile")
	}
}
