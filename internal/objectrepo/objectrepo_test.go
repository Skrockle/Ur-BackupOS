package objectrepo

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

var testTime = time.Unix(1_700_000_000, 0)

// fakeS3 is a bounded object store with the few S3 semantics the routes use.
type fakeS3 struct {
	mu       sync.Mutex
	objects  map[string][]byte
	requests []string
	override func(http.ResponseWriter, *http.Request) bool
	pageSize int
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path)
	if !strings.Contains(r.Header.Get("Authorization"), "Credential=access/") || !strings.Contains(r.Header.Get("Authorization"), "host;") {
		w.WriteHeader(403)
		return
	}
	if f.override != nil && f.override(w, r) {
		return
	}
	key := strings.TrimPrefix(r.URL.Path, "/bucket")
	if key == "" {
		f.list(w, r)
		return
	}
	key = key[1:]
	data, exists := f.objects[key]
	switch r.Method {
	case "PUT":
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return
		}
		if exists && r.Header.Get("If-None-Match") == "*" {
			w.WriteHeader(412)
			return
		}
		f.objects[key] = body
	case "GET", "HEAD":
		if !exists {
			w.WriteHeader(404)
			if r.Method == "GET" {
				io.WriteString(w, "<Error><Code>NoSuchKey</Code></Error>")
			}
			return
		}
		http.ServeContent(w, r, "", testTime, bytes.NewReader(data))
	case "DELETE":
		delete(f.objects, key)
		w.WriteHeader(204)
	}
}

func (f *fakeS3) list(w http.ResponseWriter, r *http.Request) {
	prefix, after := r.URL.Query().Get("prefix"), r.URL.Query().Get("continuation-token")
	var keys []string
	for key := range f.objects {
		if strings.HasPrefix(key, prefix) && key > after {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	truncated, next := false, ""
	if len(keys) > f.pageSize {
		keys, truncated = keys[:f.pageSize], true
		next = keys[len(keys)-1]
	}
	fmt.Fprintf(w, "<ListBucketResult><IsTruncated>%t</IsTruncated><NextContinuationToken>%s</NextContinuationToken>", truncated, next)
	for _, key := range keys {
		fmt.Fprintf(w, "<Contents><Key>%s</Key><Size>%d</Size></Contents>", key, len(f.objects[key]))
	}
	io.WriteString(w, "</ListBucketResult>")
}

func fixture(t *testing.T) (*fakeS3, *Repository) {
	t.Helper()
	fake := &fakeS3{objects: map[string][]byte{}, pageSize: 2}
	server := httptest.NewTLSServer(fake)
	t.Cleanup(server.Close)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	repository, err := Open(Config{Endpoint: server.URL, CACertPath: ca, Bucket: "bucket", Prefix: "repo", Access: []byte("access"), Secret: []byte("synthetic-secret")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(repository.Close)
	return fake, repository
}

func named(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

// call reports aborted for a response the handler deliberately cut off.
func call(h http.Handler, method, path, body string, header ...string) (w *httptest.ResponseRecorder, aborted bool) {
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, path, reader)
	for i := 0; i+1 < len(header); i += 2 {
		request.Header.Set(header[i], header[i+1])
	}
	w = httptest.NewRecorder()
	defer func() {
		if value := recover(); value != nil {
			if value != http.ErrAbortHandler {
				panic(value)
			}
			aborted = true
		}
	}()
	h.ServeHTTP(w, request)
	return w, false
}

func TestAppendKeepsNativeLayoutAndNeverReplaces(t *testing.T) {
	fake, repository := fixture(t)
	h := repository.Handler(Append)
	pack := named("pack")
	if w, _ := call(h, "POST", "/data/"+pack, "pack"); w.Code != 200 {
		t.Fatal("upload refused", w.Code)
	}
	if string(fake.objects["repo/data/"+pack[:2]+"/"+pack]) != "pack" {
		t.Fatal("native S3 layout changed")
	}
	if w, _ := call(h, "POST", "/data/"+pack, "pack"); w.Code != 200 {
		t.Fatal("verified repetition refused", w.Code)
	}
	if w, _ := call(h, "POST", "/data/"+pack, "PACK"); w.Code != 400 {
		t.Fatal("wrong repetition accepted", w.Code)
	}
	fake.objects["repo/index/"+named("index")] = []byte("truncated")
	if w, _ := call(h, "POST", "/index/"+named("index"), "index"); w.Code != 403 {
		t.Fatal("differing stored object was reported as saved", w.Code)
	}
	if string(fake.objects["repo/index/"+named("index")]) != "truncated" {
		t.Fatal("stored object replaced")
	}
	if w, _ := call(h, "POST", "/data/"+named("other"), "wrong"); w.Code != 400 {
		t.Fatal("content without its name accepted", w.Code)
	}
	if len(fake.objects) != 2 {
		t.Fatal("rejected content left an object")
	}
}

// The storage side decides a race that the existence check could not see.
func TestAppendReportsLostRaceAsProtected(t *testing.T) {
	fake, repository := fixture(t)
	fake.override = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == "HEAD" {
			w.WriteHeader(404)
			return true
		}
		return false
	}
	key := "repo/snapshots/" + named("point")
	fake.objects[key] = []byte("older")
	if w, _ := call(repository.Handler(Append), "POST", "/snapshots/"+named("point"), "point"); w.Code != 403 {
		t.Fatal("lost race reported as saved", w.Code)
	}
	if string(fake.objects[key]) != "older" {
		t.Fatal("existing point replaced")
	}
}

func TestProfilesRefuseDestructiveAndForeignRoutes(t *testing.T) {
	fake, repository := fixture(t)
	id := named("x")
	for _, name := range []string{"repo/config", "repo/keys/" + id, "repo/snapshots/" + id, "repo/index/" + id, "repo/locks/" + id, "repo/data/" + id[:2] + "/" + id, "foreign/config"} {
		fake.objects[name] = []byte("x")
	}
	common := [][2]string{
		{"POST", "/config"}, {"POST", "/keys/" + id}, {"DELETE", "/config"}, {"DELETE", "/keys/" + id}, {"DELETE", "/snapshots/" + id}, {"DELETE", "/data/" + id}, {"DELETE", "/index/" + id}, {"DELETE", "/locks/"},
		{"PUT", "/data/" + id}, {"GET", "/"}, {"GET", "/data"}, {"GET", "/other/" + id}, {"GET", "/data/" + id[:2] + "/" + id}, {"GET", "/data/../config"}, {"GET", "/data/" + strings.ToUpper(id)}, {"GET", "/config?x=1"}, {"GET", "/%63onfig/"}, {"HEAD", "/data/"}, {"POST", "/?create=true"},
	}
	restore := append([][2]string{{"POST", "/data/" + id}, {"POST", "/index/" + id}, {"POST", "/snapshots/" + id}, {"DELETE", "/locks/" + id}}, common...)
	for access, cases := range map[Access][][2]string{Append: common, Restore: restore} {
		h := repository.Handler(access)
		for _, c := range cases {
			body := ""
			if c[0] == "POST" {
				body = "x"
			}
			if w, _ := call(h, c[0], c[1], body); w.Code != 403 && w.Code != 404 {
				t.Errorf("profile %d accepted %v: %d", access, c, w.Code)
			}
		}
	}
	if len(fake.objects) != 7 || len(fake.requests) != 0 {
		t.Fatal("refused route reached the storage", fake.requests)
	}
}

func TestRestoreManagesOnlyItsOwnLock(t *testing.T) {
	fake, repository := fixture(t)
	h := repository.Handler(Restore)
	own, foreign := named("own"), named("foreign")
	fake.objects["repo/locks/"+foreign] = []byte("foreign")
	if w, _ := call(h, "POST", "/locks/"+own, "own"); w.Code != 200 {
		t.Fatal("read lock refused", w.Code)
	}
	if w, _ := call(h, "DELETE", "/locks/"+foreign, ""); w.Code != 403 {
		t.Fatal("foreign lock removed", w.Code)
	}
	if w, _ := call(h, "DELETE", "/locks/"+own, ""); w.Code != 200 || len(fake.objects) != 1 {
		t.Fatal("own lock kept", w.Code)
	}
}

func TestReadPreservesRangesAndDistinguishesMissingStorage(t *testing.T) {
	fake, repository := fixture(t)
	h := repository.Handler(Restore)
	id := named("0123456789")
	fake.objects["repo/data/"+id[:2]+"/"+id] = []byte("0123456789")
	if w, _ := call(h, "GET", "/data/"+id, "", "Range", "bytes=2-4"); w.Code != 206 || w.Body.String() != "234" {
		t.Fatal("range changed", w.Code, w.Body.String())
	}
	if w, _ := call(h, "HEAD", "/data/"+id, ""); w.Code != 200 || w.Header().Get("Content-Length") != "10" {
		t.Fatal("size lost", w.Code)
	}
	for _, value := range []string{"bytes=0-1,4-5", "bytes=-5", "items=0-1", "bytes=5-2"} {
		if w, _ := call(h, "GET", "/data/"+id, "", "Range", value); w.Code != 416 {
			t.Error("range accepted", value, w.Code)
		}
	}
	if w, _ := call(h, "GET", "/config", ""); w.Code != 404 {
		t.Fatal("missing object", w.Code)
	}
	fake.override = func(w http.ResponseWriter, _ *http.Request) bool {
		w.WriteHeader(404)
		io.WriteString(w, "<Error><Code>NoSuchBucket</Code></Error>")
		return true
	}
	for _, path := range []string{"/config", "/snapshots/"} {
		if w, _ := call(h, "GET", path, "", "Accept", contentTypeV2); w.Code != 502 {
			t.Error("missing bucket looks like missing data", path, w.Code)
		}
	}
	fake.override = func(w http.ResponseWriter, _ *http.Request) bool {
		w.Header().Set("Location", "https://foreign.invalid/")
		w.WriteHeader(307)
		return true
	}
	if w, _ := call(h, "GET", "/config", ""); w.Code != 502 || w.Header().Get("Location") != "" {
		t.Fatal("storage redirect followed", w.Code)
	}
}

func TestListingIsCompleteOrFails(t *testing.T) {
	fake, repository := fixture(t)
	h := repository.Handler(Append)
	want := map[string]int64{}
	for i := range 5 {
		content := strings.Repeat("x", i+1)
		id := named(content)
		want[id] = int64(i + 1)
		fake.objects["repo/data/"+id[:2]+"/"+id] = []byte(content)
	}
	w, aborted := call(h, "GET", "/data/", "", "Accept", contentTypeV2)
	var got []listed
	if aborted || w.Code != 200 || w.Header().Get("Content-Type") != contentTypeV2 || json.Unmarshal(w.Body.Bytes(), &got) != nil || len(got) != len(want) {
		t.Fatal("paged listing incomplete", w.Code, w.Body.String())
	}
	for _, entry := range got {
		if want[entry.Name] != entry.Size {
			t.Fatal("listing changed", entry)
		}
	}
	if w, _ := call(h, "GET", "/locks/", "", "Accept", contentTypeV2); w.Code != 200 || w.Body.String() != "[]" {
		t.Fatal("empty listing", w.Code, w.Body.String())
	}
	if w, _ := call(h, "GET", "/data/", ""); w.Code != 406 {
		t.Fatal("unsupported listing version", w.Code)
	}
	pages := 0
	fake.override = func(w http.ResponseWriter, _ *http.Request) bool {
		if pages++; pages > 1 {
			w.WriteHeader(500)
			return true
		}
		return false
	}
	if _, aborted := call(h, "GET", "/data/", "", "Accept", contentTypeV2); !aborted {
		t.Fatal("failed later page ended as a complete listing")
	}
	fake.override = nil
	fake.objects["repo/snapshots/unknown"] = []byte("x")
	if w, _ := call(h, "GET", "/snapshots/", "", "Accept", contentTypeV2); w.Code != 502 {
		t.Fatal("unknown object ignored", w.Code)
	}
}

func TestUploadBoundsAndStorageFailure(t *testing.T) {
	fake, repository := fixture(t)
	h := repository.Handler(Append)
	request := httptest.NewRequest("POST", "/data/"+named("x"), strings.NewReader("x"))
	request.ContentLength = MaxObjectBytes + 1
	w := httptest.NewRecorder()
	if h.ServeHTTP(w, request); w.Code != 413 {
		t.Fatal("oversized object", w.Code)
	}
	request.ContentLength = -1
	w = httptest.NewRecorder()
	if h.ServeHTTP(w, request); w.Code != 411 {
		t.Fatal("unbounded object", w.Code)
	}
	if len(fake.requests) != 0 {
		t.Fatal("refused upload reached the storage")
	}
	fake.override = func(w http.ResponseWriter, r *http.Request) bool {
		if r.Method == "PUT" {
			w.WriteHeader(503)
			return true
		}
		return false
	}
	if w, _ := call(h, "POST", "/data/"+named("x"), "x"); w.Code != 502 {
		t.Fatal("failed storage write reported as saved", w.Code)
	}
	repository.Close()
	if w, _ := call(h, "GET", "/config", ""); w.Code != 502 && w.Code != 503 {
		t.Fatal("closed repository answered", w.Code)
	}
}

func TestOpenRequiresPinnedEndpoint(t *testing.T) {
	_, repository := fixture(t)
	ca := filepath.Join(t.TempDir(), "ca.pem")
	if err := os.WriteFile(ca, []byte("no certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	valid := Config{Endpoint: repository.endpoint, CACertPath: ca, Bucket: "bucket", Access: []byte("a"), Secret: []byte("s")}
	if _, err := Open(valid); err == nil {
		t.Fatal("CA without certificate accepted")
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.Endpoint = "http://127.0.0.1:1" }, func(c *Config) { c.Endpoint = "https://user@127.0.0.1:1" }, func(c *Config) { c.Endpoint = "https://127.0.0.1:1/path" },
		func(c *Config) { c.Bucket = "" }, func(c *Config) { c.Bucket = "a/b" }, func(c *Config) { c.Prefix = "../other" }, func(c *Config) { c.Secret = nil },
	} {
		c := valid
		change(&c)
		if _, err := Open(c); err == nil {
			t.Error("invalid repository accepted", c.Endpoint, c.Bucket, c.Prefix)
		}
	}
}

func TestInspectTellsEmptyInterruptedAndInitializedApart(t *testing.T) {
	fake, repository := fixture(t)
	fake.objects["repo-other/config"] = []byte("foreign")
	check := func(step, want string, wantUsed bool) {
		t.Helper()
		config, used, err := repository.Inspect(context.Background())
		if err != nil || string(config) != want || used != wantUsed {
			t.Fatal(step, string(config), used, err)
		}
	}
	check("empty", "", false)
	fake.objects["repo/keys/"+named("key")] = []byte("key")
	check("interrupted", "", true)
	fake.objects["repo/config"] = []byte("config")
	check("initialized", "config", true)
	for _, status := range []int{403, 500} {
		fake.override = func(w http.ResponseWriter, r *http.Request) bool {
			if strings.HasSuffix(r.URL.Path, "/config") {
				w.WriteHeader(status)
				return true
			}
			return false
		}
		if _, _, err := repository.Inspect(context.Background()); err == nil {
			t.Fatal("storage failure read as a missing repository", status)
		}
	}
}

// Only the fixed answer of RustFS to a reached bucket quota ends a backup at
// once; everything else stays a failure that is worth repeating.
func TestReachedLimitIsToldApart(t *testing.T) {
	quota := "<Error><Code>InvalidRequest</Code><Message>Bucket quota exceeded. Current usage: 9 bytes, limit: 9 bytes</Message></Error>"
	for _, c := range []struct {
		status int
		body   string
		want   int
	}{
		{400, quota, http.StatusInsufficientStorage},
		{400, "<Error><Code>InvalidRequest</Code><Message>something else</Message></Error>", 502},
		{400, "<Error><Code>AccessDenied</Code><Message>Bucket quota exceeded. x</Message></Error>", 502},
		{400, "Bucket quota exceeded. ", 502},
		{400, "", 502},
		{400, quota[:60], 502},
		{503, quota, 502},
		{403, quota, 502},
		{503, "<Error><Code>ServiceUnavailable</Code><Message>Storage reached its minimum free drive threshold.</Message></Error>", 502},
	} {
		fake, repository := fixture(t)
		full := 0
		repository.Full = func() { full++ }
		fake.override = func(w http.ResponseWriter, r *http.Request) bool {
			if r.Method != "PUT" {
				return false
			}
			w.WriteHeader(c.status)
			io.WriteString(w, c.body)
			return true
		}
		w, _ := call(repository.Handler(Append), "POST", "/data/"+named("x"), "x")
		if w.Code != c.want || (full == 1) != (c.want == http.StatusInsufficientStorage) {
			t.Errorf("%d %q: %d, noted %d times", c.status, c.body, w.Code, full)
		}
		if strings.Contains(w.Body.String(), "usage") {
			t.Error("storage message passed on")
		}
	}
}
