// Package auditnet provides a closed mTLS metadata protocol. Requests cannot
// select destinations, proxies, trust roots, roles or arbitrary remote paths.
package auditnet

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/auditwire"
	"ur-backupos/internal/netguard"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/witness"
)

var rejected = errors.New("independent audit transport unavailable")

type ClientConfig struct {
	URL             string `json:"url"`
	CAFile          string `json:"ca_file"`
	CertificateFile string `json:"certificate_file"`
	KeyFile         string `json:"key_file"`
}
type Client struct {
	trustFiles       []string
	http             *http.Client
	url, fingerprint string
}

func roots(path string) (*x509.CertPool, error) {
	data, err := privatefs.ReadPrivate(path, 64<<10)
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(data) {
		return nil, rejected
	}
	return pool, nil
}
func keypair(certFile, keyFile string) (tls.Certificate, error) {
	cert, err := privatefs.ReadPrivate(certFile, 16<<10)
	if err != nil {
		return tls.Certificate{}, rejected
	}
	key, err := privatefs.ReadPrivate(keyFile, 16<<10)
	if err != nil {
		return tls.Certificate{}, rejected
	}
	defer clear(key)
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		return pair, rejected
	}
	return pair, nil
}
func LoadClient(path string) (*Client, error) {
	data, err := privatefs.ReadPrivate(path, 16<<10)
	var cfg ClientConfig
	if err != nil || strictjson.Decode(data, &cfg) != nil {
		return nil, rejected
	}
	return NewClient(cfg)
}
func NewClient(cfg ClientConfig) (*Client, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return nil, rejected
	}
	for _, path := range []string{cfg.CAFile, cfg.CertificateFile, cfg.KeyFile} {
		if !filepath.IsAbs(path) {
			return nil, rejected
		}
	}
	trust, err := roots(cfg.CAFile)
	if err != nil {
		return nil, err
	}
	pair, err := keypair(cfg.CertificateFile, cfg.KeyFile)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) {
		return nil, rejected
	}
	sum := sha256.Sum256(pair.Certificate[0])
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 3 * time.Second}).DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, RootCAs: trust, Certificates: []tls.Certificate{pair}, NextProtos: []string{"http/1.1"}}, TLSHandshakeTimeout: 3 * time.Second, ResponseHeaderTimeout: 3 * time.Second, MaxConnsPerHost: 2, DisableKeepAlives: true}
	u.Path = ""
	u.RawPath = ""
	return &Client{trustFiles: []string{cfg.CAFile, cfg.CertificateFile, cfg.KeyFile}, http: &http.Client{Transport: transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return rejected }}, url: u.String(), fingerprint: hex.EncodeToString(sum[:])}, nil
}
func (c *Client) Fingerprint() string             { return c.fingerprint }
func (c *Client) SameEndpoint(other *Client) bool { return c.url == other.url }
func (c *Client) call(ctx context.Context, path string, body any, out any) error {
	var data []byte
	method := http.MethodGet
	if body != nil {
		var err error
		data, err = json.Marshal(body)
		if err != nil || len(data) > auditwire.MaxBody {
			return rejected
		}
		method = http.MethodPost
	}
	request, err := http.NewRequestWithContext(ctx, method, c.url+path, bytes.NewReader(data))
	if err != nil {
		return rejected
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Cache-Control", "no-store")
	response, err := c.http.Do(request)
	if err != nil {
		return rejected
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || response.TLS == nil || len(response.TLS.VerifiedChains) == 0 {
		return rejected
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, (16<<10)+1))
	if err != nil || len(raw) > 16<<10 || strictjson.Decode(raw, out) != nil {
		return rejected
	}
	return nil
}
func (c *Client) Head(ctx context.Context) (h auditwire.Head, err error) {
	err = c.call(ctx, "/v1/head", nil, &h)
	if err == nil && !h.Valid() {
		err = rejected
	}
	return
}
func (c *Client) Publish(ctx context.Context, b auditwire.Batch) (r auditwire.Receipt, err error) {
	err = c.call(ctx, "/v1/batches", b, &r)
	return
}
func (c *Client) Recover(ctx context.Context, r auditwire.RecoveryRequest) (g auditwire.Grant, err error) {
	err = c.call(ctx, "/v1/recovery", r, &g)
	return
}

type ServerConfig struct {
	Listen               string   `json:"listen"`
	CertificateFile      string   `json:"certificate_file"`
	KeyFile              string   `json:"key_file"`
	ClientCAFile         string   `json:"client_ca_file"`
	StateDir             string   `json:"state_dir"`
	RecoveryFingerprints []string `json:"recovery_fingerprints"`
}
type Server struct {
	http  *http.Server
	store *witness.Store
}

func NewServer(cfg ServerConfig) (*Server, error) {
	addr, err := netip.ParseAddrPort(cfg.Listen)
	if err != nil || (!addr.Addr().IsLoopback() && !addr.Addr().IsPrivate()) || addr.Addr().IsUnspecified() || len(cfg.RecoveryFingerprints) == 0 || len(cfg.RecoveryFingerprints) > 8 {
		return nil, rejected
	}
	pins := map[string]bool{}
	for _, fp := range cfg.RecoveryFingerprints {
		if !auditwire.Hex(fp, 32) || pins[fp] {
			return nil, rejected
		}
		pins[fp] = true
	}
	pair, err := keypair(cfg.CertificateFile, cfg.KeyFile)
	if err != nil {
		return nil, err
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil || time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) || leaf.VerifyHostname(addr.Addr().String()) != nil {
		return nil, rejected
	}
	trust, err := roots(cfg.ClientCAFile)
	if err != nil {
		return nil, err
	}
	store, err := witness.Open(context.Background(), cfg.StateDir)
	if err != nil {
		return nil, err
	}
	head, err := store.Head(context.Background())
	if err != nil || pins[head.Writer] {
		_ = store.Close()
		return nil, rejected
	}
	slots := make(chan struct{}, 8)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "busy", 503)
			return
		}
		deny := func() { http.Error(w, "audit request rejected", 403) }
		if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 || len(r.TLS.PeerCertificates) > 8 || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" {
			deny()
			return
		}
		intermediates := x509.NewCertPool()
		for _, cert := range r.TLS.PeerCertificates[1:] {
			intermediates.AddCert(cert)
		}
		cert, err := access.VerifyClientCertificate(r.TLS.PeerCertificates[0], trust, intermediates, time.Now())
		if err != nil {
			deny()
			return
		}
		head, err := store.Head(r.Context())
		if err != nil {
			http.Error(w, "audit storage unavailable", 503)
			return
		}
		fp := cert.Fingerprint()
		read := func(out any) bool {
			if r.Method != "POST" || r.Header.Get("Content-Type") != "application/json" || len(r.Header.Values("Content-Type")) != 1 || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Sec-Fetch-Site")) != 0 {
				return false
			}
			raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, auditwire.MaxBody))
			return err == nil && strictjson.Decode(raw, out) == nil
		}
		var result any
		switch r.URL.Path {
		case "/v1/head":
			if r.Method != "GET" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 || (fp != head.Writer && !pins[fp]) {
				deny()
				return
			}
			result = head
		case "/v1/batches":
			var b auditwire.Batch
			if fp != head.Writer || pins[fp] || !read(&b) {
				deny()
				return
			}
			result, err = store.Accept(r.Context(), fp, b)
		case "/v1/recovery":
			var request auditwire.RecoveryRequest
			if !pins[fp] || fp == head.Writer || !read(&request) || pins[request.Writer] || pins[request.Admin] {
				deny()
				return
			}
			result, err = store.Recover(r.Context(), fp, request)
		default:
			deny()
			return
		}
		if err != nil {
			deny()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(result)
	})
	server := &http.Server{Addr: cfg.Listen, Handler: handler, TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}, ClientCAs: trust, ClientAuth: tls.RequireAndVerifyClientCert, SessionTicketsDisabled: true, NextProtos: []string{"http/1.1"}}, ReadHeaderTimeout: 3 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	return &Server{http: server, store: store}, nil
}
func (s *Server) Serve(ctx context.Context, listener net.Listener) error {
	stopped := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-ctx.Done():
			_ = s.http.Close()
		case <-stopped:
		}
	}()
	err := s.http.Serve(tls.NewListener(&netguard.Listener{Listener: listener, Slots: make(chan struct{}, 64)}, s.http.TLSConfig))
	close(stopped)
	<-done
	closeErr := s.store.Close()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return errors.Join(rejected, closeErr)
	}
	return closeErr
}
func (s *Server) Run(ctx context.Context) error {
	listener, err := net.Listen("tcp", s.http.Addr)
	if err != nil {
		return errors.Join(rejected, s.store.Close())
	}
	return s.Serve(ctx, listener)
}

// TrustFiles identifies protected local inputs for shared path isolation.
// The returned copy contains paths only, never key or certificate contents.
func (c *Client) TrustFiles() []string { return append([]string(nil), c.trustFiles...) }
