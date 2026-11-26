//go:build linux && amd64

package nativelab

import (
	"io"
	"net"
	"sync/atomic"
	"testing"
	"time"
)

func TestTLSStreamMeterSeparatesDirectionsAndCountsActualIO(t *testing.T) {
	client, peer := net.Pipe()
	defer client.Close()
	defer peer.Close()
	deadline := time.Now().Add(time.Second)
	if err := client.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	if err := peer.SetDeadline(deadline); err != nil {
		t.Fatal(err)
	}
	total := new(tlsStreamMeter)
	counted := &meteredTLSConn{Conn: peer, total: total}
	result := make(chan error, 1)
	go func() {
		if _, err := io.WriteString(client, "in!"); err != nil {
			result <- err
			return
		}
		_, err := io.CopyN(io.Discard, client, 5)
		result <- err
	}()
	if n, err := counted.Read(make([]byte, 64)); n != 3 || err != nil {
		t.Fatalf("read: %d, %v", n, err)
	}
	if n, err := counted.Write([]byte("out!!")); n != 5 || err != nil {
		t.Fatalf("write: %d, %v", n, err)
	}
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	client.Close()
	if _, err := counted.Write([]byte("not counted")); err == nil {
		t.Fatal("closed peer write succeeded")
	}
	if got := total.in.Load(); got != 3 {
		t.Errorf("TLS stream in = %d, want 3", got)
	}
	if got := total.out.Load(); got != 5 {
		t.Errorf("TLS stream out = %d, want 5", got)
	}
}

type tlsStreamMeter struct{ in, out atomic.Uint64 }

type meteredTLSConn struct {
	net.Conn
	total *tlsStreamMeter
}

// Wrap TCP beneath TLS. Count returned socket bytes, not HTTP bodies,
// Ethernet/IP/TCP headers, retransmissions, or loopback interface totals.
func (c *meteredTLSConn) Read(p []byte) (int, error) {
	n, err := c.Conn.Read(p)
	c.total.in.Add(uint64(n))
	return n, err
}

func (c *meteredTLSConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.total.out.Add(uint64(n))
	return n, err
}

type meteredTLSListener struct {
	net.Listener
	total *tlsStreamMeter
}

func (l meteredTLSListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &meteredTLSConn{Conn: c, total: l.total}, nil
}
