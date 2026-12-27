package restgateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
)

func TestBackendsServeOnlyTheBoundAgent(t *testing.T) {
	object := strings.Repeat("a", 64)
	reached := 0
	g, e := NewBackends([]Backend{{Binding: Binding{SourceID: "source", RepositoryID: "repo"}, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reached++
		if r.URL.Path != "/data/"+object || len(r.Header) != 1 || r.Header.Get("Range") != "bytes=0-1" || r.Host != "native.invalid" || r.TLS != nil {
			t.Errorf("foreign input reached the backend: %s %v", r.URL.Path, r.Header)
		}
	})}})
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	call := func(method, path string, principal access.Principal) int {
		r := httptest.NewRequest(method, Prefix+path, nil)
		r.Header.Set("Authorization", "attacker")
		r.Header.Set("Cookie", "attacker")
		r.Header.Set("Range", "bytes=0-1")
		w := httptest.NewRecorder()
		g.ServeAgent(w, r, principal)
		return w.Code
	}
	if code := call("GET", "repo/data/"+object, agent()); code != 200 || reached != 1 {
		t.Fatal("bound agent refused", code)
	}
	foreignRepository, foreignSource, administrator := agent(), agent(), agent()
	foreignRepository.RepositoryIDs = []string{"other"}
	foreignSource.SourceIDs = []string{"other"}
	administrator.Role = access.Administrator
	for name, principal := range map[string]access.Principal{"repository": foreignRepository, "source": foreignSource, "administrator": administrator} {
		if code := call("GET", "repo/data/"+object, principal); code != 404 {
			t.Error("foreign principal accepted", name, code)
		}
	}
	for _, request := range [][2]string{{"DELETE", "repo/data/" + object}, {"DELETE", "repo/snapshots/" + object}, {"POST", "repo/keys/" + object}, {"POST", "repo/config"}, {"GET", "other/config"}, {"GET", "repo/data/../config"}} {
		if code := call(request[0], request[1], agent()); code != 404 {
			t.Error("unsafe route accepted", request, code)
		}
	}
	if reached != 1 {
		t.Fatal("refused request reached the backend", reached)
	}
	g.Close()
	if code := call("GET", "repo/data/"+object, agent()); code != 503 || reached != 1 {
		t.Fatal("closed gateway still serves", code)
	}
}

func TestBackendsRefuseInvalidBindings(t *testing.T) {
	ok := http.NotFoundHandler()
	valid := Backend{Binding: Binding{SourceID: "source", RepositoryID: "repo"}, Handler: ok}
	for name, backends := range map[string][]Backend{
		"none":      nil,
		"handler":   {{Binding: valid.Binding}},
		"source":    {{Binding: Binding{RepositoryID: "repo"}, Handler: ok}},
		"duplicate": {valid, valid},
	} {
		if g, e := NewBackends(backends); e == nil || g != nil {
			t.Error("invalid backends accepted", name)
		}
	}
}

// A computer beyond the transfer budget waits instead of failing its backup.
func TestBackendsQueueBeyondTheTransferBudget(t *testing.T) {
	entered, release := make(chan struct{}, 32), make(chan struct{})
	g, e := NewBackends([]Backend{{Binding: Binding{SourceID: "source", RepositoryID: "repo"}, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		entered <- struct{}{}
		<-release
		io.WriteString(w, "ok")
	})}})
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	codes := make(chan int, 17)
	for range 17 {
		go func() {
			w := httptest.NewRecorder()
			g.ServeAgent(w, httptest.NewRequest("GET", Prefix+"repo/config", nil), agent())
			codes <- w.Code
		}()
	}
	for range 16 {
		<-entered
	}
	select {
	case <-entered:
		t.Fatal("transfer budget exceeded")
	case code := <-codes:
		t.Fatal("waiting request was refused", code)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	for range 17 {
		if code := <-codes; code != 200 {
			t.Fatal("queued request failed", code)
		}
	}
}

// With Admit the gateway asks for every request, and a refused one never
// reaches the repository.
func TestBackendsServeOnlyTheAdmittedExecution(t *testing.T) {
	reached, running := 0, 0
	g, e := NewBackends([]Backend{{Binding: Binding{SourceID: "source", RepositoryID: "repo"}, Handler: http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reached++
		if running != 1 || r.Header.Get(ExecutionHeader) != "" {
			t.Error("request not counted, or execution passed on")
		}
	})}})
	if e != nil {
		t.Fatal(e)
	}
	defer g.Close()
	g.Admit = func(name string, b Binding, execution string) (func(), bool) {
		if name != agent().ID || b.RepositoryID != "repo" || execution != "current" {
			return nil, false
		}
		running++
		return func() { running-- }, true
	}
	for _, c := range []struct {
		executions []string
		code       int
	}{{nil, 403}, {[]string{"old"}, 403}, {[]string{"current", "current"}, 403}, {[]string{"current"}, 200}} {
		r := httptest.NewRequest("GET", Prefix+"repo/config", nil)
		for _, execution := range c.executions {
			r.Header.Add(ExecutionHeader, execution)
		}
		w := httptest.NewRecorder()
		g.ServeAgent(w, r, agent())
		if w.Code != c.code || running != 0 {
			t.Error(c.executions, w.Code, running)
		}
	}
	if reached != 1 {
		t.Fatal("refused execution reached the repository", reached)
	}
}
