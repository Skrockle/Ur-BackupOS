package restgateway

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"ur-backupos/internal/access"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/testsupport"
)

func agent() access.Principal {
	return access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}
}
func fixture(t *testing.T, handler http.HandlerFunc) *Gateway {
	t.Helper()
	if !privatefs.Supported() {
		t.Skip("private Unix socket unsupported")
	}
	dir, e := os.MkdirTemp("", "ubos-gateway-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	dir = testsupport.CanonicalPath(t, dir)
	path := filepath.Join(dir, "native.sock")
	listener, e := net.Listen("unix", path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(path, 0o600); e != nil {
		t.Fatal(e)
	}
	server := &http.Server{Handler: handler}
	done := make(chan struct{})
	go func() { server.Serve(listener); close(done) }()
	t.Cleanup(func() { server.Close(); <-done })
	g, e := New(path, []Binding{{SourceID: "source", RepositoryID: "repo"}})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(g.Close)
	return g
}
func TestGatewayRewritesOnlyAuthorizedNativeRoute(t *testing.T) {
	var reached atomic.Int32
	g := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		if r.URL.Path != "/s-source/r-repo/data/"+strings.Repeat("a", 64) {
			t.Error("incorrect native path", r.URL.Path)
		}
		if r.Header.Get(NativeIdentityHeader) != "s-source" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Forwarded") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Other-Identity") != "" {
			t.Error("untrusted identity forwarded")
		}
		body, e := io.ReadAll(r.Body)
		if e != nil || !bytes.Equal(body, []byte("encrypted blob")) {
			t.Error("native body changed")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	r := httptest.NewRequest(http.MethodPost, Prefix+"repo/data/"+strings.Repeat("a", 64), strings.NewReader("encrypted blob"))
	for _, key := range []string{NativeIdentityHeader, "Authorization", "Cookie", "Forwarded", "X-Forwarded-For", "X-Other-Identity"} {
		r.Header.Set(key, "attacker")
	}
	r.Header.Set("Connection", NativeIdentityHeader+", X-Other-Identity")
	w := httptest.NewRecorder()
	g.ServeAgent(w, r, agent())
	if w.Code != http.StatusNoContent || reached.Load() != 1 {
		t.Fatal("valid native upload failed", w.Code)
	}
}
func TestGatewayRejectsForeignAmbiguousAndDestructiveRequests(t *testing.T) {
	var reached atomic.Int32
	g := fixture(t, func(w http.ResponseWriter, _ *http.Request) { reached.Add(1); w.WriteHeader(204) })
	id := strings.Repeat("b", 64)
	cases := [][2]string{
		{"GET", Prefix + "foreign/config"}, {"POST", Prefix + "repo/config"}, {"DELETE", Prefix + "repo/"},
		{"POST", Prefix + "repo/?create=true"}, {"POST", Prefix + "repo/keys/" + id},
		{"DELETE", Prefix + "repo/snapshots/" + id}, {"DELETE", Prefix + "repo/data/" + id}, {"DELETE", Prefix + "repo/index/" + id},
		{"GET", Prefix + "repo/../foreign/config"}, {"GET", Prefix + "repo//config"}, {"GET", Prefix + "repo/%63onfig"},
		{"GET", Prefix + "repo/config?"}, {"GET", Prefix + "repo/config?x=y"}, {"GET", Prefix + "repo/extra/config"},
		{"GET", Prefix + "repo/keys/../config"}, {"GET", Prefix + "repo/data/not-a-digest"}, {"PUT", Prefix + "repo/data/" + id},
		{"GET", "http://foreign.invalid" + Prefix + "repo/config"},
	}
	for _, c := range cases {
		w := httptest.NewRecorder()
		g.ServeAgent(w, httptest.NewRequest(c[0], c[1], nil), agent())
		if w.Code != 404 {
			t.Errorf("unsafe route accepted %v: %d", c, w.Code)
		}
	}
	for _, change := range []func(*access.Principal){
		func(p *access.Principal) { p.SourceIDs = []string{"foreign"} }, func(p *access.Principal) { p.RepositoryIDs = []string{"foreign"} },
		func(p *access.Principal) { p.Role = access.Administrator; p.SourceIDs = nil; p.RepositoryIDs = nil },
		func(p *access.Principal) { p.Role = access.BackupOperator }, func(p *access.Principal) { p.Role = access.Auditor },
	} {
		p := agent()
		change(&p)
		w := httptest.NewRecorder()
		g.ServeAgent(w, httptest.NewRequest("GET", Prefix+"repo/config", nil), p)
		if w.Code != 404 {
			t.Fatal("unrelated principal reached native data", p.Role)
		}
	}
	if reached.Load() != 0 {
		t.Fatal("rejected request reached native service")
	}
}
func TestGatewayBoundsRequestsAndNativeResponses(t *testing.T) {
	var reached atomic.Int32
	g := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		reached.Add(1)
		w.Header().Set("Location", "https://foreign.invalid")
		w.WriteHeader(307)
	})
	request := httptest.NewRequest("POST", Prefix+"repo/data/"+strings.Repeat("c", 64), nil)
	request.ContentLength = MaxObjectBytes + 1
	w := httptest.NewRecorder()
	g.ServeAgent(w, request, agent())
	if w.Code != 413 || reached.Load() != 0 {
		t.Fatal("oversized request forwarded")
	}
	w = httptest.NewRecorder()
	g.ServeAgent(w, httptest.NewRequest("GET", Prefix+"repo/config", nil), agent())
	if w.Code != 502 || w.Header().Get("Location") != "" {
		t.Fatal("native redirect escaped")
	}
	small := &limitedResponse{ReadCloser: io.NopCloser(strings.NewReader("12345")), remaining: 4}
	data, e := io.ReadAll(small)
	if e == nil || string(data) != "1234" {
		t.Fatal("native response bound failed")
	}
}
func TestGatewayCancellationClosesNativeRequest(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	g := fixture(t, func(w http.ResponseWriter, r *http.Request) { close(started); <-r.Context().Done(); close(stopped) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := httptest.NewRequest("GET", Prefix+"repo/config", nil).WithContext(ctx)
	done := make(chan struct{})
	go func() { g.ServeAgent(httptest.NewRecorder(), r, agent()); close(done) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("native request not reached")
	}
	cancel()
	for _, ch := range []chan struct{}{done, stopped} {
		select {
		case <-ch:
		case <-time.After(3 * time.Second):
			t.Fatal("native cancellation lost")
		}
	}
}

func TestGatewayBoundsParallelRequestsAndCancelsOnClose(t *testing.T) {
	started := make(chan struct{}, 16)
	g := fixture(t, func(w http.ResponseWriter, r *http.Request) { started <- struct{}{}; <-r.Context().Done() })
	done := make(chan struct{}, 16)
	for i := 0; i < 16; i++ {
		go func() {
			g.ServeAgent(httptest.NewRecorder(), httptest.NewRequest("GET", Prefix+"repo/config", nil), agent())
			done <- struct{}{}
		}()
	}
	for i := 0; i < 16; i++ {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			g.Close()
			t.Fatal("bounded worker did not reach backend")
		}
	}
	w := httptest.NewRecorder()
	g.ServeAgent(w, httptest.NewRequest("GET", Prefix+"repo/config", nil), agent())
	if w.Code != 503 {
		g.Close()
		t.Fatal("parallel request bound ignored", w.Code)
	}
	g.Close()
	for i := 0; i < 16; i++ {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("gateway close did not cancel active request")
		}
	}
	w = httptest.NewRecorder()
	g.ServeAgent(w, httptest.NewRequest("GET", Prefix+"repo/config", nil), agent())
	if w.Code != 503 {
		t.Fatal("closed gateway accepted work")
	}
}
func TestGatewayRejectsReplacedSocketEvenWithPooledConnection(t *testing.T) {
	var reached atomic.Int32
	g := fixture(t, func(w http.ResponseWriter, _ *http.Request) { reached.Add(1); w.WriteHeader(204) })
	request := func() int {
		w := httptest.NewRecorder()
		g.ServeAgent(w, httptest.NewRequest("GET", Prefix+"repo/config", nil), agent())
		return w.Code
	}
	if request() != 204 {
		t.Fatal("native connection not established")
	}
	if e := os.Remove(g.socket); e != nil {
		t.Fatal(e)
	}
	replacement, e := net.Listen("unix", g.socket)
	if e != nil {
		t.Fatal(e)
	}
	defer replacement.Close()
	if e = os.Chmod(g.socket, 0o600); e != nil {
		t.Fatal(e)
	}
	if request() != 503 || reached.Load() != 1 {
		t.Fatal("replaced native socket reused pooled authority")
	}
}

func TestNativeNamespaceCannotConfuseReservedObjectTypes(t *testing.T) {
	g := fixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/s-data/r-config/config" || r.Header.Get(NativeIdentityHeader) != "s-data" {
			t.Error("native reserved type confused with repository binding")
		}
		w.WriteHeader(204)
	})
	g.bindings = map[string]Binding{"config": {SourceID: "data", RepositoryID: "config"}}
	principal := access.Principal{ID: "agent", Role: access.Agent, SourceIDs: []string{"data"}, RepositoryIDs: []string{"config"}}
	w := httptest.NewRecorder()
	g.ServeAgent(w, httptest.NewRequest("GET", Prefix+"config/config", nil), principal)
	if w.Code != 204 {
		t.Fatal("valid reserved application ID could not reach safe native namespace")
	}
}

type deadlineRecorder struct {
	*httptest.ResponseRecorder
	read, write time.Time
}

func (w *deadlineRecorder) SetReadDeadline(t time.Time) error  { w.read = t; return nil }
func (w *deadlineRecorder) SetWriteDeadline(t time.Time) error { w.write = t; return nil }
func TestOnlyAuthorizedNativeRequestsExtendIODeadline(t *testing.T) {
	g := fixture(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) })
	now := time.Now()
	w := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	g.ServeAgent(w, httptest.NewRequest("GET", Prefix+"repo/config", nil), agent())
	if w.Code != 204 || w.read.Before(now.Add(4*time.Minute)) || w.read.After(now.Add(5*time.Minute+time.Second)) || !w.write.Equal(w.read) {
		t.Fatal("native IO window not bounded and applied")
	}
	p := agent()
	p.RepositoryIDs = []string{"foreign"}
	w = &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	g.ServeAgent(w, httptest.NewRequest("GET", Prefix+"repo/config", nil), p)
	if w.Code != 404 || !w.read.IsZero() || !w.write.IsZero() {
		t.Fatal("denied request extended connection deadline")
	}
}

func TestNativeTransportRejectsBrowserContextBeforeUpload(t *testing.T) {
	var reached atomic.Int32
	g := fixture(t, func(w http.ResponseWriter, _ *http.Request) { reached.Add(1); w.WriteHeader(204) })
	for _, header := range []string{"Origin", "Sec-Fetch-Site"} {
		r := httptest.NewRequest("POST", Prefix+"repo/data/"+strings.Repeat("d", 64), strings.NewReader("encrypted blob"))
		r.Header.Set(header, "https://untrusted.invalid")
		w := httptest.NewRecorder()
		g.ServeAgent(w, r, agent())
		if w.Code != 404 {
			t.Error("browser-context native request accepted", header, w.Code)
		}
	}
	if reached.Load() != 0 {
		t.Fatal("browser-context request reached native receiver")
	}
}
