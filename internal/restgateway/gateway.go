// Package restgateway bounds native REST access after the shared HTTPS owner
// has authenticated a current principal. It is not an authentication service.
package restgateway

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
)

const Prefix = "/rest/v1/repositories/"
const NativeIdentityHeader = "X-Urbackupos-Source"

// ExecutionHeader names the job execution a computer works on. It is a claim
// that Admit checks, never an identity.
const ExecutionHeader = "X-Urbackupos-Execution"
const MaxObjectBytes int64 = 64 << 20

type Binding struct{ SourceID, RepositoryID string }
type Gateway struct {
	// Admit decides whether the named execution of an authenticated agent may
	// use its repository now. The returned function ends the request. Nil
	// admits every authenticated agent. Set it before serving.
	Admit func(agent string, b Binding, execution string) (func(), bool)

	backends   map[string]http.Handler
	socket     string
	socketInfo os.FileInfo
	bindings   map[string]Binding
	transport  *http.Transport
	inflight   chan struct{}
	ctx        context.Context
	cancel     context.CancelFunc
}

// New accepts only a pre-existing private native Unix socket, never a caller URL.
// The native owner must also enable private repositories, append-only and quota.
func New(socket string, bindings []Binding) (*Gateway, error) {
	if len(bindings) < 1 || len(bindings) > 32 {
		return nil, errors.New("invalid native bindings")
	}
	canonical, e := privatefs.Destination(socket)
	if e != nil || canonical != socket {
		return nil, errors.New("private native socket required")
	}
	parent, e := os.Lstat(filepath.Dir(socket))
	if e != nil || !parent.IsDir() || !privatefs.PrivateOwned(parent) {
		return nil, errors.New("private socket parent required")
	}
	info, e := os.Lstat(socket)
	if e != nil || info.Mode()&os.ModeSocket == 0 || !privatefs.PrivateOwned(info) {
		return nil, errors.New("private native socket required")
	}
	g := &Gateway{socket: socket, socketInfo: info, bindings: map[string]Binding{}, inflight: make(chan struct{}, 16)}
	for _, b := range bindings {
		if !identifiers.Valid(b.SourceID) || !identifiers.Valid(b.RepositoryID) {
			return nil, errors.New("invalid native binding")
		}
		if _, exists := g.bindings[b.RepositoryID]; exists {
			return nil, errors.New("duplicate native repository")
		}
		g.bindings[b.RepositoryID] = b
	}
	g.ctx, g.cancel = context.WithCancel(context.Background())
	g.transport = &http.Transport{Proxy: nil, DisableCompression: true, MaxConnsPerHost: 16, MaxIdleConns: 16, MaxIdleConnsPerHost: 16, IdleConnTimeout: 30 * time.Second, ResponseHeaderTimeout: 30 * time.Second, MaxResponseHeaderBytes: 8 << 10,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			if !g.socketCurrent() {
				return nil, errors.New("native socket identity changed")
			}
			return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", g.socket)
		}}
	return g, nil
}

// Backend is one appliance-side repository behind the gateway. Its handler
// receives only "/config", "/<kind>/" and "/<kind>/<id>" of that repository.
type Backend struct {
	Binding
	Handler http.Handler
}

// NewBackends serves repositories from handlers inside this process instead
// of a separate native service. The caller owns and closes the backends.
func NewBackends(backends []Backend) (*Gateway, error) {
	if len(backends) < 1 || len(backends) > 32 {
		return nil, errors.New("invalid native bindings")
	}
	g := &Gateway{backends: map[string]http.Handler{}, bindings: map[string]Binding{}, inflight: make(chan struct{}, 16)}
	for _, b := range backends {
		if !identifiers.Valid(b.SourceID) || !identifiers.Valid(b.RepositoryID) || b.Handler == nil {
			return nil, errors.New("invalid native binding")
		}
		if _, exists := g.bindings[b.RepositoryID]; exists {
			return nil, errors.New("duplicate native repository")
		}
		g.bindings[b.RepositoryID], g.backends[b.RepositoryID] = b.Binding, b.Handler
	}
	g.ctx, g.cancel = context.WithCancel(context.Background())
	return g, nil
}
func (g *Gateway) Close() {
	g.cancel()
	if g.transport != nil {
		g.transport.CloseIdleConnections()
	}
}

// acquire takes one transfer slot. Several computers may legitimately exceed
// the budget of in-process backends for a moment, so those requests wait.
func (g *Gateway) acquire(ctx context.Context) bool {
	select {
	case g.inflight <- struct{}{}:
		return true
	default:
	}
	if g.backends == nil {
		return false
	}
	timer := time.NewTimer(time.Minute)
	defer timer.Stop()
	select {
	case g.inflight <- struct{}{}:
		return true
	case <-ctx.Done():
	case <-g.ctx.Done():
	case <-timer.C:
	}
	return false
}
func (g *Gateway) socketCurrent() bool {
	if g.backends != nil {
		return true
	}
	info, e := os.Lstat(g.socket)
	return e == nil && info.Mode()&os.ModeSocket != 0 && privatefs.PrivateOwned(info) && os.SameFile(info, g.socketInfo)
}
func objectID(id string) bool {
	if len(id) != 64 {
		return false
	}
	for _, c := range id {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
func nativeRoute(r *http.Request) (repository, suffix string, ok bool) {
	if r.URL == nil || len(r.URL.Path) > 256 || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" || r.URL.Fragment != "" || r.URL.Opaque != "" || r.URL.IsAbs() || !strings.HasPrefix(r.URL.Path, Prefix) {
		return "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, Prefix), "/")
	if len(parts) < 2 || len(parts) > 3 || !identifiers.Valid(parts[0]) {
		return "", "", false
	}
	repository = parts[0]
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	if len(parts) == 2 && parts[1] == "config" {
		return repository, "config", read
	}
	kind := parts[1]
	switch kind {
	case "data", "keys", "locks", "snapshots", "index":
	default:
		return "", "", false
	}
	if len(parts) != 3 {
		return "", "", false
	}
	name := parts[2]
	if name == "" {
		return repository, kind + "/", r.Method == http.MethodGet
	}
	if !objectID(name) {
		return "", "", false
	}
	allowed := read || (r.Method == http.MethodPost && kind != "keys") || (r.Method == http.MethodDelete && kind == "locks")
	return repository, kind + "/" + name, allowed
}

type limitedResponse struct {
	io.ReadCloser
	remaining int64
}

func (b *limitedResponse) Read(p []byte) (int, error) {
	if b.remaining == 0 {
		var one [1]byte
		n, e := b.ReadCloser.Read(one[:])
		if n > 0 {
			return 0, errors.New("native response exceeds limit")
		}
		return 0, e
	}
	if int64(len(p)) > b.remaining {
		p = p[:b.remaining]
	}
	n, e := b.ReadCloser.Read(p)
	b.remaining -= int64(n)
	return n, e
}

// ServeAgent must be called only with a freshly authenticated shared principal.
// No request certificate, role, query or header is interpreted as a principal.
func (g *Gateway) ServeAgent(w http.ResponseWriter, r *http.Request, principal access.Principal) {
	deny := func() { http.Error(w, "repository route unavailable", http.StatusNotFound) }
	// Agent transport follows the common non-browser identity contract.
	if len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Sec-Fetch-Site")) != 0 {
		deny()
		return
	}
	id, suffix, ok := nativeRoute(r)
	b, exists := g.bindings[id]
	if !ok || !exists || !principal.Allows(access.NativeRepository, access.Scope{SourceID: b.SourceID, RepositoryIDs: []string{b.RepositoryID}}) {
		deny()
		return
	}
	if g.Admit != nil {
		execution := r.Header.Values(ExecutionHeader)
		if len(execution) != 1 {
			http.Error(w, "execution not admitted", http.StatusForbidden)
			return
		}
		done, admitted := g.Admit(principal.ID, b, execution[0])
		if !admitted {
			http.Error(w, "execution not admitted", http.StatusForbidden)
			return
		}
		defer done()
	}
	if r.ContentLength > MaxObjectBytes {
		http.Error(w, "native request too large", http.StatusRequestEntityTooLarge)
		return
	}
	if r.Method != http.MethodPost && (r.ContentLength != 0 || len(r.TransferEncoding) != 0) {
		deny()
		return
	}
	if len(r.Trailer) > 0 || len(r.Header.Values("Accept")) > 1 || len(r.Header.Values("Range")) > 1 || len(r.Header.Get("Range")) > 128 {
		deny()
		return
	}
	accept := r.Header.Get("Accept")
	if accept != "" && accept != "application/vnd.x.restic.rest.v1" && accept != "application/vnd.x.restic.rest.v2" {
		deny()
		return
	}
	if g.ctx.Err() != nil || !g.socketCurrent() {
		http.Error(w, "native backend unavailable", http.StatusServiceUnavailable)
		return
	}
	if !g.acquire(r.Context()) {
		http.Error(w, "native backend busy", http.StatusServiceUnavailable)
		return
	}
	defer func() { <-g.inflight }()
	// The shared management server has short default body/write deadlines.
	// Only an authorized bounded native request receives its longer IO window.
	deadline := time.Now().Add(5 * time.Minute)
	controller := http.NewResponseController(w)
	for _, e := range []error{controller.SetReadDeadline(deadline), controller.SetWriteDeadline(deadline)} {
		if e != nil && !errors.Is(e, http.ErrNotSupported) {
			http.Error(w, "native connection unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	stop := context.AfterFunc(g.ctx, cancel)
	defer stop()
	// Ending the context does not wake a read from the computer. The deadline
	// does, so a revoked computer cannot finish the object it is sending.
	ended := make(chan struct{})
	unwatch := context.AfterFunc(ctx, func() {
		defer close(ended)
		_ = controller.SetReadDeadline(time.Now())
		_ = controller.SetWriteDeadline(time.Now())
	})
	defer func() {
		if !unwatch() {
			<-ended
		}
	}()
	r = r.Clone(ctx)
	r.Body = http.MaxBytesReader(w, r.Body, MaxObjectBytes)
	if g.backends != nil {
		// Only native protocol inputs reach the backend, as with the proxy.
		inner := &http.Request{Method: r.Method, URL: &url.URL{Path: "/" + suffix}, Proto: r.Proto, ProtoMajor: r.ProtoMajor, ProtoMinor: r.ProtoMinor, Header: make(http.Header), Body: r.Body, ContentLength: r.ContentLength, Host: "native.invalid"}
		for _, name := range []string{"Accept", "Range"} {
			if value := r.Header.Get(name); value != "" {
				inner.Header.Set(name, value)
			}
		}
		g.backends[id].ServeHTTP(w, inner.WithContext(ctx))
		return
	}
	proxy := &httputil.ReverseProxy{Transport: g.transport, ErrorLog: log.New(io.Discard, "", 0),
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(&url.URL{Scheme: "http", Host: "native.invalid"})
			p.Out.URL.Path = "/s-" + b.SourceID + "/r-" + b.RepositoryID + "/" + suffix
			p.Out.URL.RawPath = ""
			p.Out.URL.RawQuery = ""
			p.Out.URL.ForceQuery = false
			p.Out.Host = "native.invalid"
			// Preserve only native protocol inputs. Incoming identity, Authorization,
			// forwarding, cookies and Connection-nominated headers never survive.
			p.Out.Header = make(http.Header)
			if accept != "" {
				p.Out.Header.Set("Accept", accept)
			}
			if value := p.In.Header.Get("Range"); value != "" {
				p.Out.Header.Set("Range", value)
			}
			if p.In.Method == http.MethodPost {
				p.Out.Header.Set("Content-Type", "application/octet-stream")
			}
			p.Out.Header.Set(NativeIdentityHeader, "s-"+b.SourceID)
			p.Out.Header.Set("User-Agent", "Ur-BackupOS-native-gateway")
			p.Out.Trailer = nil
		},
		ModifyResponse: func(resp *http.Response) error {
			if resp.StatusCode >= 300 && resp.StatusCode < 400 || resp.ContentLength > MaxObjectBytes {
				return errors.New("invalid native response")
			}
			resp.Body = &limitedResponse{ReadCloser: resp.Body, remaining: MaxObjectBytes}
			resp.Header.Del("Set-Cookie")
			resp.Header.Del("Location")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "native backend unavailable", http.StatusBadGateway)
		},
	}
	proxy.ServeHTTP(w, r)
}
