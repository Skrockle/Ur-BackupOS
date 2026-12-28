package agentclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/testsupport"
)

func TestControllersAcceptOneAddressOrABoundedList(t *testing.T) {
	for _, single := range []string{"https://controller.invalid", "https://192.168.1.20:9300/"} {
		if got, e := Controllers(single, nil); e != nil || len(got) != 1 {
			t.Fatal("single address refused", single, e)
		}
	}
	if got, e := Controllers("", []string{"https://192.168.1.20:9300", "https://10.0.0.5:9300"}); e != nil || len(got) != 2 || got[1].String() != "https://10.0.0.5:9300" {
		t.Fatal("list refused", got, e)
	}
	many := []string{"https://a", "https://b", "https://c", "https://d", "https://e"}
	for name, bad := range map[string]struct {
		single string
		list   []string
	}{
		"none": {}, "both": {"https://a", []string{"https://b"}}, "too many": {"", many}, "twice": {"", []string{"https://a", "https://a/"}},
		"plain http in list": {"", []string{"https://a", "http://b"}}, "credentials in list": {"", []string{"https://a", "https://u:p@b"}}, "path in list": {"", []string{"https://a", "https://b/x"}}, "empty entry": {"", []string{"https://a", ""}},
	} {
		if _, e := Controllers(bad.single, bad.list); e == nil {
			t.Fatal("accepted", name)
		}
	}
}

type controllerFixture struct {
	url       string
	calls     atomic.Int32
	handshake atomic.Int32
}

func startController(t *testing.T, caDirectory, issuedFor string) *controllerFixture {
	t.Helper()
	cert, key, e := pki.IssueServer(caDirectory, netip.MustParseAddr(issuedFor), nil, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	pair, e := tls.X509KeyPair(cert, key)
	if e != nil {
		t.Fatal(e)
	}
	fixture := &controllerFixture{}
	front := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fixture.calls.Add(1) }))
	front.Config.ErrorLog = log.New(io.Discard, "", 0)
	front.TLS = &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}, Certificates: []tls.Certificate{pair}, GetConfigForClient: func(*tls.ClientHelloInfo) (*tls.Config, error) {
		fixture.handshake.Add(1)
		return nil, nil
	}}
	front.StartTLS()
	t.Cleanup(front.Close)
	fixture.url = "https://" + front.Listener.Addr().String()
	return fixture
}

func TestControllerDialerTriesOnlyVerifiedAddresses(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private files unsupported")
	}
	base := testsupport.TempDir(t)
	ca, foreign := filepath.Join(base, "ca"), filepath.Join(base, "foreign")
	for _, directory := range []string{ca, foreign} {
		if e := pki.InitializeServerCA(directory, time.Now().UTC()); e != nil {
			t.Fatal(e)
		}
	}
	data, e := os.ReadFile(filepath.Join(ca, "ca.pem"))
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(data)
	closed, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	gone := "https://" + closed.Addr().String()
	closed.Close()
	impostor := startController(t, foreign, "127.0.0.1")
	elsewhere := startController(t, ca, "192.168.1.99")
	genuine := startController(t, ca, "127.0.0.1")
	client := func(addresses ...string) (*http.Client, *url.URL) {
		controllers, e := Controllers("", addresses)
		if e != nil {
			t.Fatal(e)
		}
		dialer := &controllerDialer{controllers: controllers, roots: roots}
		transport := dialer.transport(func() *tls.Certificate { return &tls.Certificate{} })
		t.Cleanup(transport.CloseIdleConnections)
		return &http.Client{Transport: transport, Timeout: 5 * time.Second}, controllers[0]
	}
	c, origin := client(gone, impostor.url, elsewhere.url, genuine.url)
	for range 2 {
		response, e := c.Post(origin.String()+"/", "application/json", nil)
		if e != nil {
			t.Fatal(e)
		}
		if response.TLS == nil || len(response.TLS.VerifiedChains) == 0 {
			t.Fatal("answer without a verified chain")
		}
		response.Body.Close()
		c.CloseIdleConnections()
	}
	if genuine.calls.Load() != 2 || impostor.calls.Load() != 0 || elsewhere.calls.Load() != 0 {
		t.Fatal("request reached an unverified server", genuine.calls.Load(), impostor.calls.Load(), elsewhere.calls.Load())
	}
	// The address that worked is tried first the next time.
	if impostor.handshake.Load() != 1 || elsewhere.handshake.Load() != 1 {
		t.Fatal("dead addresses tried again", impostor.handshake.Load(), elsewhere.handshake.Load())
	}
	c, origin = client(impostor.url, elsewhere.url, gone)
	if response, e := c.Get(origin.String()); e == nil {
		response.Body.Close()
		t.Fatal("fell back to an unverified server")
	}
	if impostor.calls.Load() != 0 || elsewhere.calls.Load() != 0 {
		t.Fatal("request reached an unverified server")
	}
}

func TestControllerDialerReachesTheNextAddressPastASilentOne(t *testing.T) {
	if !privatefs.Supported() {
		t.Skip("private files unsupported")
	}
	ca := filepath.Join(testsupport.TempDir(t), "ca")
	if e := pki.InitializeServerCA(ca, time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile(filepath.Join(ca, "ca.pem"))
	if e != nil {
		t.Fatal(e)
	}
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(data)
	// Accepts connections in the kernel and never answers.
	silent, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer silent.Close()
	genuine := startController(t, ca, "127.0.0.1")
	controllers, e := Controllers("", []string{"https://" + silent.Addr().String(), genuine.url})
	if e != nil {
		t.Fatal(e)
	}
	dialer := &controllerDialer{controllers: controllers, roots: roots}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, e := dialer.dial(ctx, "tcp", func() *tls.Certificate { return &tls.Certificate{} })
	if e != nil {
		t.Fatal(e)
	}
	conn.Close()
}
