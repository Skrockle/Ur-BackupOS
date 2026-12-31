package storageprov

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestAwaitEngine(t *testing.T) {
	var asked, refuse atomic.Int32
	refuse.Store(3)
	engine := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if asked.Add(1) <= refuse.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer engine.Close()
	ca := filepath.Join(t.TempDir(), "ca.pem")
	wait := func(limit time.Duration) error {
		return AwaitEngine(context.Background(), engine.URL, ca, limit, time.Millisecond)
	}
	if wait(50*time.Millisecond) == nil || asked.Load() != 0 {
		t.Fatal("asked without the certificate of the engine")
	}
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: engine.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := wait(10 * time.Second); err != nil || asked.Load() != 4 {
		t.Fatalf("after %d questions: %v", asked.Load(), err)
	}
	refuse.Store(1 << 30)
	if wait(50*time.Millisecond) == nil {
		t.Fatal("503 counted as an answer")
	}
	engine.Close()
	if wait(50*time.Millisecond) == nil {
		t.Fatal("no answer counted as one")
	}
}
