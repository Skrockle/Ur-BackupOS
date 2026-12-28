package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/restgateway"
	"ur-backupos/internal/state"
)

// A computer is revoked in the middle of an upload over a connection that
// stays open: the object never completes and the next request is refused.
func TestRevocationStopsTheRunningUpload(t *testing.T) {
	t.Run("HTTP/1.1", func(t *testing.T) { revokeDuringUpload(t, false) })
	t.Run("HTTP/2", func(t *testing.T) { revokeDuringUpload(t, true) })
}

func revokeDuringUpload(t *testing.T, http2 bool) {
	f := browserFixtureWithConfig(t, false, false, nil)
	store := f.server.state
	object := strings.Repeat("a", 64)
	var agent access.Principal
	ids, err := store.ListIdentities(context.Background(), state.LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range ids {
		if m.Role == access.Agent && m.State == "active" {
			agent = access.Principal{ID: m.ID, Role: m.Role, SourceIDs: m.SourceIDs, RepositoryIDs: m.RepositoryIDs}
		}
	}
	if agent.ID == "" {
		t.Fatal("fixture has no computer")
	}
	sum := sha256.Sum256(f.peers["agent"].cert.Certificate[0])
	fp := hex.EncodeToString(sum[:])
	arrived, finished := make(chan struct{}, 1), make(chan error, 2)
	gateway, err := restgateway.NewBackends([]restgateway.Backend{{Binding: restgateway.Binding{SourceID: agent.SourceIDs[0], RepositoryID: agent.RepositoryIDs[0]}, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var one [1]byte
		_, _ = io.ReadFull(r.Body, one[:])
		arrived <- struct{}{}
		_, err := io.Copy(io.Discard, r.Body)
		finished <- err
	})}})
	if err != nil {
		t.Fatal(err)
	}
	defer gateway.Close()
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveRepository(w, r, store, gateway, agent, fp, false)
	}))
	server.EnableHTTP2 = http2
	server.StartTLS()
	defer server.Close()
	body, sender := io.Pipe()
	defer sender.Close()
	request, _ := http.NewRequest("POST", server.URL+restgateway.Prefix+agent.RepositoryIDs[0]+"/data/"+object, body)
	request.ContentLength = 1 << 20
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		if res, err := server.Client().Do(request); err == nil {
			res.Body.Close()
		}
	}()
	if _, err = sender.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	<-arrived
	from := time.Now()
	if err = store.RevokeIdentity(context.Background(), agent.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-finished:
		if err == nil {
			t.Fatal("object completed after the revocation")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("upload goes on after the revocation")
	}
	t.Log("ended after", time.Since(from))
	sender.Close()
	<-answered
	res, err := server.Client().Get(server.URL + restgateway.Prefix + agent.RepositoryIDs[0] + "/config")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatal("revoked computer served", res.StatusCode)
	}
}
