package repochannel

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/testsupport"
)

func directory(t *testing.T) string {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("private Unix socket unsupported")
	}
	dir, e := os.MkdirTemp("", "ubos-ch-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return testsupport.CanonicalPath(t, dir)
}

func TestChannelServesUntilClose(t *testing.T) {
	dir := directory(t)
	// The socket of an ended owner is replaced.
	stale, e := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: filepath.Join(dir, Name)})
	if e != nil {
		t.Fatal(e)
	}
	stale.SetUnlinkOnClose(false)
	stale.Close()
	if e = os.Mkdir(filepath.Join(dir, "locks"), 0o700); e != nil {
		t.Fatal(e)
	}
	channel, e := Open(dir, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "served") }))
	if e != nil {
		t.Fatal(e)
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, Name))
	}}}
	response, e := client.Get("http://native.invalid/config")
	if e != nil {
		t.Fatal(e)
	}
	body, e := io.ReadAll(response.Body)
	response.Body.Close()
	if e != nil || string(body) != "served" {
		t.Fatal("channel content differs", e)
	}
	info, e := os.Lstat(filepath.Join(dir, Name))
	if e != nil || info.Mode().Perm() != 0o600 {
		t.Fatal("channel socket is not private", e)
	}
	if e = channel.Close(); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Lstat(filepath.Join(dir, Name)); !os.IsNotExist(e) {
		t.Fatal("channel socket left behind", e)
	}
}

func TestChannelRefusesForeignDirectories(t *testing.T) {
	handler := http.NotFoundHandler()
	refuse := func(name, dir string, h http.Handler) {
		t.Helper()
		if channel, e := Open(dir, h); e == nil {
			channel.Close()
			t.Error("unsafe channel accepted", name)
		}
	}
	refuse("handler", directory(t), nil)
	refuse("relative", "relative", handler)
	refuse("missing", filepath.Join(directory(t), "missing"), handler)
	for name, prepare := range map[string]func(string) error{
		"repository": func(d string) error { return os.WriteFile(filepath.Join(d, "config"), []byte("x"), 0o600) },
		"lock": func(d string) error {
			if e := os.Mkdir(filepath.Join(d, "locks"), 0o700); e != nil {
				return e
			}
			return os.WriteFile(filepath.Join(d, "locks", "x"), nil, 0o600)
		},
		"file as socket": func(d string) error { return os.WriteFile(filepath.Join(d, Name), nil, 0o600) },
		"public":         func(d string) error { return os.Chmod(d, 0o755) },
	} {
		dir := directory(t)
		if e := prepare(dir); e != nil {
			t.Fatal(e)
		}
		refuse(name, dir, handler)
	}
}
