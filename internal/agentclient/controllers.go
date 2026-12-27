package agentclient

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"
)

func parseController(value string) (*url.URL, error) {
	u, e := url.Parse(value)
	if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || u.RawPath != "" || (u.Path != "" && u.Path != "/") {
		return nil, ErrTransport
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

// Controllers validates either the single address or the list of addresses.
// Giving both, none, too many or the same address twice is an error.
func Controllers(single string, list []string) ([]*url.URL, error) {
	if (single == "") == (len(list) == 0) || len(list) > MaxControllers {
		return nil, ErrTransport
	}
	if single != "" {
		list = []string{single}
	}
	seen := map[string]bool{}
	out := make([]*url.URL, 0, len(list))
	for _, value := range list {
		u, e := parseController(value)
		if e != nil || seen[u.Host] {
			return nil, ErrTransport
		}
		seen[u.Host] = true
		out = append(out, u)
	}
	return out, nil
}

// controllerDialer opens verified connections to one controller that may be
// reachable at several addresses. An address counts only after a complete TLS
// handshake whose certificate the server CA confirms for exactly that address;
// there is no unverified fallback. No request is sent before that, so trying
// the next address never repeats one.
type controllerDialer struct {
	controllers []*url.URL
	roots       *x509.CertPool
	preferred   atomic.Int32
}

func (d *controllerDialer) transport(certificate func() *tls.Certificate) *http.Transport {
	return &http.Transport{Proxy: nil, DialTLSContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return d.dial(ctx, network, certificate)
	}, ResponseHeaderTimeout: 3 * time.Second, MaxResponseHeaderBytes: 8 << 10, MaxConnsPerHost: 2, MaxIdleConns: 2, MaxIdleConnsPerHost: 2, IdleConnTimeout: 30 * time.Second, DisableCompression: true}
}

func (d *controllerDialer) dial(ctx context.Context, network string, certificate func() *tls.Certificate) (net.Conn, error) {
	// With several addresses a silent one must leave time for the next within
	// the request limit; a full round that still fails starts one further.
	limit := 3 * time.Second
	if len(d.controllers) > 1 {
		limit = 1500 * time.Millisecond
	}
	start := int(d.preferred.Load())
	for offset := range d.controllers {
		index := (start + offset) % len(d.controllers)
		conn, e := d.attempt(ctx, network, d.controllers[index], certificate, limit)
		if e == nil {
			d.preferred.Store(int32(index))
			return conn, nil
		}
		if ctx.Err() != nil {
			d.preferred.Store(int32((index + 1) % len(d.controllers)))
			return nil, ctx.Err()
		}
	}
	return nil, errors.New("no verified controller address")
}

func (d *controllerDialer) attempt(ctx context.Context, network string, controller *url.URL, certificate func() *tls.Certificate, limit time.Duration) (net.Conn, error) {
	port := controller.Port()
	if port == "" {
		port = "443"
	}
	raw, e := (&net.Dialer{Timeout: limit}).DialContext(ctx, network, net.JoinHostPort(controller.Hostname(), port))
	if e != nil {
		return nil, e
	}
	conn := tls.Client(raw, &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: d.roots, ServerName: controller.Hostname(), NextProtos: []string{"http/1.1"},
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return certificate(), nil }})
	handshake, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	if e = conn.HandshakeContext(handshake); e != nil {
		raw.Close()
		return nil, e
	}
	return conn, nil
}
