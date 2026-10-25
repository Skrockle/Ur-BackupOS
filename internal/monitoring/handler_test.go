package monitoring

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHandlerRejectsMissingSource(t *testing.T) {
	var typedNil *Store
	for _, source := range []SnapshotSource{nil, typedNil} {
		if _, err := NewHandler(source); err == nil {
			t.Fatal("missing source accepted")
		}
	}
}

func TestHandlerReadOnlyAndNoFreshening(t *testing.T) {
	store := NewStore()
	if err := store.Publish(fixture()); err != nil {
		t.Fatal(err)
	}
	handler, err := NewHandler(store)
	if err != nil {
		t.Fatal(err)
	}
	var previous string
	for i := 0; i < 2; i++ {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		if r.Code != 200 || strings.Contains(r.Body.String(), "go_gc_") || strings.Contains(r.Body.String(), "process_") {
			t.Fatal("wrong metrics response or global registry leak")
		}
		if i > 0 && r.Body.String() != previous {
			t.Fatal("scrape changed business state or freshness")
		}
		previous = r.Body.String()
	}
	for _, tc := range []struct {
		method, path string
		code         int
	}{
		{"POST", "/metrics", 405}, {"HEAD", "/metrics", 405},
		{"GET", "/metrics?target=SECRET_MARKER", 400}, {"GET", "/metrics?name[]=SECRET_MARKER", 400},
		{"GET", "/metrics?", 400}, {"GET", "/debug/pprof/SECRET_MARKER", 404},
	} {
		r := httptest.NewRecorder()
		handler.ServeHTTP(r, httptest.NewRequest(tc.method, tc.path, nil))
		if r.Code != tc.code || strings.Contains(r.Body.String(), "SECRET_MARKER") {
			t.Fatalf("unsafe route response: %d %s", r.Code, r.Body.String())
		}
	}
	bad := fixture()
	bad.Policies[0].ID = "SECRET_MARKER"
	if err := store.Publish(bad); err == nil {
		t.Fatal("bad fixture accepted")
	}
	r := httptest.NewRecorder()
	handler.ServeHTTP(r, httptest.NewRequest("GET", "/metrics", nil))
	if strings.Contains(r.Body.String(), "SECRET_MARKER") || strings.Contains(r.Body.String(), "urbackupos_backup_") {
		t.Fatal("invalid state leaked business metrics")
	}
}

func TestHandlerConcurrentRequestsAndTimeoutHoldSlots(t *testing.T) {
	for _, timeout := range []time.Duration{time.Second, 20 * time.Millisecond} {
		t.Run(timeout.String(), func(t *testing.T) {
			entered := make(chan struct{}, 2)
			release := make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			defer unblock()
			source := sourceFunc(func() Snapshot {
				entered <- struct{}{}
				select {
				case <-release:
				case <-time.After(2 * time.Second):
				}
				return fixture()
			})
			handler, err := newHandler(source, timeout)
			if err != nil {
				t.Fatal(err)
			}
			responses := make(chan int, 2)
			for i := 0; i < 2; i++ {
				go func() {
					r := httptest.NewRecorder()
					handler.ServeHTTP(r, httptest.NewRequest("GET", "/metrics", nil))
					responses <- r.Code
				}()
			}
			for i := 0; i < 2; i++ {
				select {
				case <-entered:
				case <-time.After(time.Second):
					t.Fatal("collector did not enter")
				}
			}
			if timeout < time.Second {
				for i := 0; i < 2; i++ {
					select {
					case code := <-responses:
						if code != 503 {
							t.Fatal("missing response deadline")
						}
					case <-time.After(time.Second):
						t.Fatal("timeout did not respond")
					}
				}
			}
			r := httptest.NewRecorder()
			handler.ServeHTTP(r, httptest.NewRequest("GET", "/metrics", nil))
			if r.Code != 503 || !strings.Contains(r.Body.String(), "Limit of concurrent requests") {
				t.Fatal("overload or timed-out collection released a slot early")
			}
			unblock()
			if timeout == time.Second {
				for i := 0; i < 2; i++ {
					select {
					case code := <-responses:
						if code != 200 {
							t.Fatal("valid request failed")
						}
					case <-time.After(time.Second):
						t.Fatal("collection did not finish")
					}
				}
			}
		})
	}
}
