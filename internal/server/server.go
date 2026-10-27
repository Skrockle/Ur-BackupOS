// Package server provides the read-only, authenticated native server foundation.
// It does not execute backup jobs or claim that a running process protects data.
package server

import (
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
	"path/filepath"
	"sync"
	"time"

	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/monitoring"
	"ur-backupos/internal/state"
	"ur-backupos/internal/updates"
)

type Client struct {
	Fingerprint string `json:"fingerprint_sha256"`
	Role        string `json:"role"`
}

type Config struct {
	Listen          string   `json:"listen"`
	CertificateFile string   `json:"certificate_file"`
	KeyFile         string   `json:"key_file"`
	ClientCAFile    string   `json:"client_ca_file"`
	Clients         []Client `json:"clients"`
	StateDir        string   `json:"state_dir,omitempty"`
}

type Server struct {
	http  *http.Server
	state *state.Store
}

// New validates all trust inputs before opening any socket. The initial
// development server deliberately accepts only explicit loopback IP addresses.
func New(cfg Config) (*Server, error) {
	addr, err := netip.ParseAddrPort(cfg.Listen)
	if err != nil || !addr.Addr().IsLoopback() || len(cfg.Clients) == 0 || len(cfg.Clients) > 32 {
		return nil, errors.New("invalid development server configuration")
	}
	roles := make(map[string]string, len(cfg.Clients))
	for _, c := range cfg.Clients {
		raw, err := hex.DecodeString(c.Fingerprint)
		if err != nil || len(raw) != sha256.Size || hex.EncodeToString(raw) != c.Fingerprint || roles[c.Fingerprint] != "" || (c.Role != "status" && c.Role != "metrics") {
			return nil, errors.New("invalid server client identity")
		}
		roles[c.Fingerprint] = c.Role
	}
	read := func(path string, private bool) ([]byte, error) {
		if !filepath.IsAbs(path) {
			return nil, errors.New("server trust path must be absolute")
		}
		data, err := updates.ReadLocal(path, 64<<10, private)
		if err != nil {
			return nil, errors.New("invalid server trust file")
		}
		return data, nil
	}
	certPEM, err := read(cfg.CertificateFile, false)
	if err != nil {
		return nil, err
	}
	keyPEM, err := read(cfg.KeyFile, true)
	if err != nil {
		return nil, err
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, errors.New("invalid server TLS key pair")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil || time.Now().Before(leaf.NotBefore) || !time.Now().Before(leaf.NotAfter) || leaf.VerifyHostname(addr.Addr().String()) != nil {
		return nil, errors.New("server certificate must be current and cover the listen IP")
	}
	caPEM, err := read(cfg.ClientCAFile, false)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("invalid server client CA")
	}
	authorize := func(state *tls.ConnectionState) (string, error) {
		if state == nil || len(state.VerifiedChains) == 0 || len(state.PeerCertificates) == 0 {
			return "", errors.New("verified client certificate required")
		}
		leaf := state.PeerCertificates[0]
		sum := sha256.Sum256(leaf.Raw)
		role := roles[hex.EncodeToString(sum[:])]
		if role == "" {
			return "", errors.New("client identity not allowed")
		}
		intermediates := x509.NewCertPool()
		for _, cert := range state.PeerCertificates[1:] {
			intermediates.AddCert(cert)
		}
		// Recheck expiry on keep-alive requests, not just during the handshake.
		if _, err := leaf.Verify(x509.VerifyOptions{Roots: roots, Intermediates: intermediates, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
			return "", errors.New("client certificate no longer valid")
		}
		return role, nil
	}
	metrics, err := monitoring.NewHandler(monitoring.NewStore())
	if err != nil {
		return nil, err
	}
	var persistent *state.Store
	if cfg.StateDir != "" {
		persistent, err = state.Open(context.Background(), cfg.StateDir)
		if err != nil {
			return nil, errors.New("configured persistent state unavailable")
		}
	}
	inflight := make(chan struct{}, 8)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		select {
		case inflight <- struct{}{}:
			defer func() { <-inflight }()
		default:
			http.Error(w, "server busy", http.StatusServiceUnavailable)
			return
		}
		role, err := authorize(r.TLS)
		if err != nil {
			http.Error(w, "client authentication required", http.StatusUnauthorized)
			return
		}
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet)
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.RawQuery != "" || r.URL.ForceQuery || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			http.Error(w, "parameters and bodies not allowed", http.StatusBadRequest)
			return
		}
		if (role == "metrics") != (r.URL.Path == "/metrics") {
			http.Error(w, "access denied", http.StatusForbidden)
			return
		}
		if role == "metrics" {
			metrics.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/healthz":
			_ = json.NewEncoder(w).Encode(struct {
				Alive bool `json:"alive"`
			}{true})
		case "/readyz":
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(struct {
				BackupReady bool `json:"backup_ready"`
			}{false})
		case "/api/v1/status":
			var counts *stateCounts
			if persistent != nil {
				snapshot, err := persistent.Snapshot(r.Context())
				if err != nil {
					http.Error(w, "persistent state unavailable", http.StatusServiceUnavailable)
					return
				}
				counts = &stateCounts{Sources: len(snapshot.Sources), Targets: len(snapshot.Targets), Policies: len(snapshot.Policies), Jobs: len(snapshot.Jobs)}
				counts.JobStates = map[string]int{"queued": 0, "running": 0, "reconciling": 0, "succeeded": 0, "failed": 0}
				for _, job := range snapshot.Jobs {
					if _, known := counts.JobStates[job.State]; known {
						counts.JobStates[job.State]++
					}
				}
			}
			_ = json.NewEncoder(w).Encode(struct {
				Build          buildinfo.Info `json:"build"`
				Phase          string         `json:"phase"`
				BackupReady    bool           `json:"backup_ready"`
				StateAvailable bool           `json:"state_available"`
				ObjectCounts   *stateCounts   `json:"object_counts,omitempty"`
			}{buildinfo.Current("urbackupos-server"), "development", false, persistent != nil, counts})
		default:
			http.Error(w, "route not found", http.StatusNotFound)
		}
	})
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert}, ClientCAs: roots, ClientAuth: tls.RequireAndVerifyClientCert, NextProtos: []string{"http/1.1"}, SessionTicketsDisabled: true,
		VerifyConnection: func(state tls.ConnectionState) error { _, err := authorize(&state); return err },
	}
	return &Server{http: &http.Server{Addr: cfg.Listen, Handler: handler, TLSConfig: tlsConfig, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0)}, state: persistent}, nil
}

type stateCounts struct {
	Sources   int            `json:"sources"`
	Targets   int            `json:"targets"`
	Policies  int            `json:"policies"`
	Jobs      int            `json:"jobs"`
	JobStates map[string]int `json:"job_states"`
}

func (s *Server) Close() error {
	err := s.http.Close()
	if s.state != nil {
		err = errors.Join(err, s.state.Close())
	}
	return err
}

// Serve owns the supplied listener and closes it on context cancellation.
// Shutdown does not install a service or persist any business state.
func (s *Server) Serve(ctx context.Context, listener net.Listener) (serveErr error) {
	defer func() {
		if closeErr := s.Close(); closeErr != nil {
			serveErr = errors.Join(serveErr, closeErr)
		}
	}()
	if ctx.Err() != nil {
		_ = listener.Close()
		return ctx.Err()
	}
	stopped := make(chan struct{})
	shutdown := make(chan error, 1)
	go func() {
		select {
		case <-ctx.Done():
			limit, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := s.http.Shutdown(limit)
			if err != nil {
				_ = s.http.Close()
			}
			shutdown <- err
		case <-stopped:
			shutdown <- nil
		}
	}()
	bounded := &limitedListener{Listener: listener, slots: make(chan struct{}, 64)}
	err := s.http.Serve(tls.NewListener(bounded, s.http.TLSConfig))
	close(stopped)
	shutdownErr := <-shutdown
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return errors.New("server listener stopped unexpectedly")
	}
	return shutdownErr
}

func (s *Server) Run(ctx context.Context) error {
	listener, err := net.Listen("tcp", s.http.Addr)
	if err != nil {
		return errors.Join(errors.New("server listener unavailable"), s.Close())
	}
	return s.Serve(ctx, listener)
}

type limitedListener struct {
	net.Listener
	slots chan struct{}
}

func (l *limitedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case l.slots <- struct{}{}:
			return &limitedConn{Conn: conn, release: func() { <-l.slots }}, nil
		default:
			_ = conn.Close()
		}
	}
}

type limitedConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *limitedConn) Close() error { err := c.Conn.Close(); c.once.Do(c.release); return err }
