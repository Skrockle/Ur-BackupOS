// Package agentclient owns the bounded agent metadata transport. It runs no
// backup command and releases no repository secret or source-helper permission.
package agentclient

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/pki"
	"ur-backupos/internal/privatefs"
)

var ErrTransport = errors.New("agent controller transport unavailable")

// errNoAnswer is an ErrTransport without any answer: the server is starting
// again, away, or refuses the certificate during the handshake.
var errNoAnswer = fmt.Errorf("%w: no answer", ErrTransport)

// MaxControllers bounds the list of addresses one agent may try.
const MaxControllers = 4

type Config struct {
	// ControllerURL is the single controller address. ControllerURLs replaces
	// it with an ordered list of addresses of the same controller; exactly one
	// of the two is set.
	ControllerURL  string
	ControllerURLs []string

	ServerCAFile, ClientCAFile, RequestDirectory, IdentityFile, CertificateFile string
	Binding                                                                     agentwire.Binding
}
type Client struct {
	http      *http.Client
	transport *http.Transport
	// origin only names the requests; dialer picks the address and checks the
	// certificate against that address.
	origin   string
	dialer   *controllerDialer
	binding  agentwire.Binding
	lifetime context.Context
	cancel   context.CancelFunc
	watches  atomic.Int32
	// Renewal (#105, stage 4): the live client certificate is swapped
	// atomically; new connections present the renewed one.
	current     atomic.Pointer[tls.Certificate]
	clientRoots *x509.CertPool
	config      Config
	// repository carries encrypted repository objects; it is separate from the
	// short metadata requests above.
	repository *http.Transport
	renewing   atomic.Bool
}

func readRoots(path string) (*x509.CertPool, error) {
	data, e := privatefs.ReadPrivate(path, 64<<10)
	if e != nil {
		return nil, ErrTransport
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(data) {
		return nil, ErrTransport
	}
	return pool, nil
}
func New(cfg Config) (*Client, error) {
	controllers, e := Controllers(cfg.ControllerURL, cfg.ControllerURLs)
	if e != nil || !cfg.Binding.Valid() {
		return nil, ErrTransport
	}
	serverRoots, e := readRoots(cfg.ServerCAFile)
	if e != nil {
		return nil, ErrTransport
	}
	clientRoots, e := readRoots(cfg.ClientCAFile)
	if e != nil {
		return nil, ErrTransport
	}
	certificate, e := pki.LoadClient(cfg.RequestDirectory, cfg.IdentityFile, cfg.CertificateFile, clientRoots)
	if e != nil {
		return nil, ErrTransport
	}
	dialer := &controllerDialer{controllers: controllers, roots: serverRoots}
	lifetime, cancel := context.WithCancel(context.Background())
	binding := cfg.Binding
	binding.PolicyIDs = append([]string(nil), binding.PolicyIDs...)
	c := &Client{origin: controllers[0].String(), dialer: dialer, binding: binding, lifetime: lifetime, cancel: cancel, clientRoots: clientRoots, config: cfg}
	c.current.Store(&certificate)
	c.transport = dialer.transport(c.current.Load)
	c.http = &http.Client{Transport: c.transport, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrTransport }}
	c.repository = dialer.transport(c.current.Load)
	c.repository.ResponseHeaderTimeout = 3 * time.Minute
	c.repository.MaxConnsPerHost, c.repository.MaxIdleConns, c.repository.MaxIdleConnsPerHost = 8, 8, 8
	return c, nil
}
func (c *Client) Close() {
	c.cancel()
	c.transport.CloseIdleConnections()
	c.repository.CloseIdleConnections()
}

// userAgent lets the console point out computers with an older agent.
var userAgent = agentwire.UserAgent(buildinfo.Current("urbackupos-agent").Time)

func (c *Client) exchange(ctx context.Context, path string, body []byte, want, limit int) ([]byte, error) {
	if c.lifetime.Err() != nil {
		return nil, ErrTransport
	}
	operation, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stop := context.AfterFunc(c.lifetime, cancel)
	defer stop()
	method := http.MethodGet
	if body != nil {
		method = http.MethodPost
	}
	request, e := http.NewRequestWithContext(operation, method, c.origin+path, bytes.NewReader(body))
	if e != nil {
		return nil, ErrTransport
	}
	request.Header.Set("User-Agent", userAgent)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	response, e := c.http.Do(request)
	if e != nil {
		return nil, errNoAnswer
	}
	defer response.Body.Close()
	if response.StatusCode != want || response.TLS == nil || len(response.TLS.VerifiedChains) == 0 || response.ContentLength > int64(limit) {
		return nil, ErrTransport
	}
	if want == 200 && response.Header.Get("Content-Type") != "application/json" {
		return nil, ErrTransport
	}
	data, e := io.ReadAll(io.LimitReader(response.Body, int64(limit)+1))
	if e != nil || len(data) > limit {
		return nil, ErrTransport
	}
	return data, nil
}
func (c *Client) Poll(ctx context.Context) ([]agentwire.Offer, error) {
	data, e := c.exchange(ctx, "/api/v1/agent/offers", nil, http.StatusOK, agentwire.MaxOffersBytes)
	if e != nil {
		return nil, e
	}
	offers, e := agentwire.DecodeOffers(data, c.binding, time.Now().UTC())
	if e != nil {
		return nil, ErrTransport
	}
	return offers, nil
}

// Report sends one observation. The controller alone decides whether the
// execution is still held: a run outlives the lease it was offered with, so the
// lease of this offer says nothing about the end of the run.
func (c *Client) Report(ctx context.Context, offer agentwire.Offer, status agentwire.Status) error {
	now := time.Now().UTC()
	bound := offer
	bound.LeaseUntil = now.Add(time.Minute)
	encoded, e := json.Marshal([]agentwire.Offer{bound})
	if e != nil {
		return ErrTransport
	}
	if _, e = agentwire.DecodeOffers(encoded, c.binding, now); e != nil {
		return ErrTransport
	}
	data, e := json.Marshal(status)
	if e != nil {
		return ErrTransport
	}
	if _, e = agentwire.DecodeStatus(data); e != nil || status.JobID != offer.JobID || status.ExecutionID != offer.ExecutionID {
		return ErrTransport
	}
	_, e = c.exchange(ctx, "/api/v1/agent/status", data, http.StatusNoContent, 0)
	return e
}

// Grant requests the recipient-encrypted repository secret for one offer that
// matches the local binding. The response is only a bounded envelope; the
// caller opens it with agentgrant.Open against the same offer and its local
// repository identity. A transport or controller refusal yields ErrTransport.
func (c *Client) Grant(ctx context.Context, offer agentwire.Offer) ([]byte, error) {
	encoded, e := json.Marshal([]agentwire.Offer{offer})
	if e != nil {
		return nil, ErrTransport
	}
	if _, e = agentwire.DecodeOffers(encoded, c.binding, time.Now().UTC()); e != nil || offer.Operation != "backup" {
		return nil, ErrTransport
	}
	request, e := json.Marshal(agentwire.GrantRequest{ProtocolVersion: agentwire.GrantVersion, JobID: offer.JobID, ExecutionID: offer.ExecutionID})
	if e != nil {
		return nil, ErrTransport
	}
	data, e := c.exchange(ctx, "/api/v1/agent/grant", request, http.StatusOK, agentwire.MaxGrantResponseBytes)
	if e != nil {
		return nil, e
	}
	defer clear(data)
	envelope, e := agentwire.DecodeGrantResponse(data)
	if e != nil {
		return nil, ErrTransport
	}
	return envelope, nil
}
