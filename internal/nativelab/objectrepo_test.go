//go:build linux && amd64

package nativelab

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"ur-backupos/internal/objectrepo"
	"ur-backupos/internal/s3sign"
)

func openObjectRepo(t *testing.T, env s3AdapterlaufEnv, prefix string) *objectrepo.Repository {
	t.Helper()
	repository, e := objectrepo.Open(objectrepo.Config{Endpoint: env.endpoint, CACertPath: env.caPath, Bucket: env.bucket, Prefix: prefix, Access: []byte(env.access), Secret: []byte(env.secret)})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(repository.Close)
	return repository
}

func objectRepoPrefix(t *testing.T) string {
	t.Helper()
	seed := make([]byte, 8)
	if _, e := rand.Read(seed); e != nil {
		t.Fatal(e)
	}
	return "objectrepo-" + hex.EncodeToString(seed)
}

// serveObjectRepo offers one access profile on a private socket and returns
// the native repository address.
func serveObjectRepo(t *testing.T, repository *objectrepo.Repository, access objectrepo.Access) string {
	t.Helper()
	dir, e := os.MkdirTemp("", "ubos-or-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	socket := filepath.Join(dir, "native.sock")
	listener, e := net.Listen("unix", socket)
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- repository.Serve(ctx, listener, access) }()
	t.Cleanup(func() {
		cancel()
		if e := <-done; e != nil {
			t.Error(e)
		}
	})
	return "rest:http+unix://" + socket + ":/"
}

// objectResticTry runs the pinned engine without any S3 credential.
func objectResticTry(t *testing.T, l nativeLab, address string, args ...string) ([]byte, error) {
	t.Helper()
	r, w, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	if _, e = w.Write(l.password); e != nil {
		t.Fatal(e)
	}
	w.Close()
	cmd := exec.Command(l.bin, append([]string{"--repo", address, "--password-file", "/proc/self/fd/3", "--json", "--no-cache"}, args...)...)
	cmd.Dir = l.root
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + l.root, "TMPDIR=" + filepath.Join(l.root, "tmp"), "GOMAXPROCS=2"}
	cmd.ExtraFiles = []*os.File{r}
	return cmd.CombinedOutput()
}

// The object routes against RustFS: restic backs up through the append
// profile, the result is readable directly over S3 and restores through the
// read profile without any S3 credential in the engine.
func TestObjectRepositorySichertUndStelltUeberRustFSWiederHer(t *testing.T) {
	env := newS3AdapterlaufEnv(t)
	l := newLab(t)
	s3EnsureBucket(t, env)
	prefix := objectRepoPrefix(t)
	direct := "s3:" + env.endpoint + "/" + env.bucket + "/" + prefix
	s3ResticRun(t, env, l, direct, "init", "--repository-version", "2")
	source := filepath.Join(l.root, "source")
	generateDataset(t, source)

	repository := openObjectRepo(t, env, prefix)
	appendAddress := serveObjectRepo(t, repository, objectrepo.Append)
	if output, e := objectResticTry(t, l, appendAddress, "backup", source); e != nil {
		t.Fatal("backup through the object routes", e, string(output))
	}
	s3ResticRun(t, env, l, direct, "check", "--read-data")
	reference := strings.TrimSpace(string(s3ResticRun(t, env, l, direct, "snapshots")))
	if strings.Count(reference, `"short_id"`) != 1 {
		t.Fatal("exactly one snapshot expected")
	}

	readAddress := serveObjectRepo(t, repository, objectrepo.Restore)
	target := filepath.Join(l.root, "restored")
	if output, e := objectResticTry(t, l, readAddress, "restore", "latest:"+source, "--target", target, "--verify"); e != nil {
		t.Fatal("restore through the object routes", e, string(output))
	}
	want, e := manifest(source)
	if e != nil {
		t.Fatal(e)
	}
	got, e := manifest(target)
	if e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatal("restored content differs")
	}
	if e = os.WriteFile(filepath.Join(source, "later"), []byte("synthetic"), 0o600); e != nil {
		t.Fatal(e)
	}
	if _, e = objectResticTry(t, l, readAddress, "backup", source); e == nil {
		t.Fatal("read profile accepted a backup")
	}
	if _, e = objectResticTry(t, l, appendAddress, "forget", "latest"); e == nil {
		t.Fatal("append profile removed a snapshot")
	}
	s3ResticRun(t, env, l, direct, "check", "--read-data")
	if strings.Count(string(s3ResticRun(t, env, l, direct, "snapshots")), `"short_id"`) != 1 {
		t.Fatal("snapshot set changed")
	}
}

// Existing objects are never replaced, wrong content never becomes an object
// and concurrent writers of one name agree on one object.
func TestObjectRepositoryErsetztKeineObjekte(t *testing.T) {
	env := newS3AdapterlaufEnv(t)
	s3EnsureBucket(t, env)
	prefix := objectRepoPrefix(t)
	call := func(repository *objectrepo.Repository, method, path string, body []byte) *httptest.ResponseRecorder {
		var request *http.Request
		if body == nil {
			request = httptest.NewRequest(method, path, nil)
		} else {
			request = httptest.NewRequest(method, path, bytes.NewReader(body))
		}
		w := httptest.NewRecorder()
		repository.Handler(objectrepo.Append).ServeHTTP(w, request)
		return w
	}
	first, second := openObjectRepo(t, env, prefix), openObjectRepo(t, env, prefix)
	content := make([]byte, 3<<20)
	if _, e := rand.Read(content); e != nil {
		t.Fatal(e)
	}
	sum := sha256.Sum256(content)
	path := "/data/" + hex.EncodeToString(sum[:])
	wrong := append([]byte(nil), content...)
	wrong[len(wrong)-1] ^= 1
	if w := call(first, "POST", path, wrong); w.Code != 400 {
		t.Fatal("wrong content accepted", w.Code)
	}
	if w := call(first, "HEAD", path, nil); w.Code != 404 {
		t.Fatal("wrong content left an object", w.Code)
	}
	var group sync.WaitGroup
	codes := make(chan int, 8)
	for i := range 8 {
		repository := []*objectrepo.Repository{first, second}[i%2]
		group.Go(func() { codes <- call(repository, "POST", path, content).Code })
	}
	group.Wait()
	close(codes)
	stored := 0
	for code := range codes {
		switch code {
		case 200:
			stored++
		case 403, 409:
		default:
			t.Error("unexpected concurrent result", code)
		}
	}
	if stored < 1 {
		t.Fatal("no writer stored the object")
	}
	if w := call(second, "GET", path, nil); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), content) {
		t.Fatal("stored object differs", w.Code)
	}
	if w := call(second, "POST", path, content); w.Code != 200 {
		t.Fatal("repeated identical upload refused", w.Code)
	}
}

// uploadRepository copies a local repository byte for byte into restic's own
// S3 layout, so object names, snapshot identity and configuration stay equal.
func uploadRepository(t *testing.T, env s3AdapterlaufEnv, directory, prefix string) {
	t.Helper()
	pem, e := os.ReadFile(env.caPath)
	if e != nil {
		t.Fatal(e)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pem)
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool}}, Timeout: 30 * time.Second}
	host := strings.TrimPrefix(env.endpoint, "https://")
	e = filepath.WalkDir(directory, func(path string, entry fs.DirEntry, e error) error {
		if e != nil || entry.IsDir() {
			return e
		}
		name, e := filepath.Rel(directory, path)
		if e != nil {
			return e
		}
		data, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		target := "/" + env.bucket + "/" + prefix + "/" + filepath.ToSlash(name)
		signed := s3sign.Sign("PUT", host, target, nil, map[string]string{"host": host}, data, env.access, env.secret, time.Now())
		request, e := http.NewRequest("PUT", env.endpoint+target, bytes.NewReader(data))
		if e != nil {
			return e
		}
		for key, value := range signed.Headers {
			if key != "host" {
				request.Header.Set(key, value)
			}
		}
		response, e := client.Do(request)
		if e != nil {
			return e
		}
		response.Body.Close()
		if response.StatusCode != 200 {
			return errors.New("repository upload refused")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
}
