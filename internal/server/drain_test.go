package server

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"testing"
	"time"
)

// A request on a connection that was accepted before the end is answered.
func TestAcceptedConnectionIsAnsweredWhileTheServiceEnds(t *testing.T) {
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	l := pausable(inner)
	accepted := make(chan struct{}, 1)
	s := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "here") }), ConnState: func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			accepted <- struct{}{}
		}
	}}
	done := make(chan error, 1)
	go func() { done <- s.Serve(l) }()
	c, err := net.Dial("tcp", inner.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	<-accepted
	l.pause()
	if late, err := net.Dial("tcp", inner.Addr().String()); err == nil {
		late.Close()
		t.Fatal("still accepting")
	}
	select {
	case err := <-done:
		t.Fatal("ended before Shutdown", err)
	case <-time.After(50 * time.Millisecond):
	}
	_, _ = io.WriteString(c, "GET / HTTP/1.0\r\n\r\n")
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if data, err := io.ReadAll(c); err != nil || len(data) < 4 || string(data[len(data)-4:]) != "here" {
		t.Fatalf("%q %v", data, err)
	}
	if err := s.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		t.Fatal(err)
	}
}
