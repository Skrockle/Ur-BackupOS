package sysupdate

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"ur-backupos/internal/spool"
)

// Console asks the web interface for its first page over verified TLS. Config is
// the server.json that names it.
type Console struct{ Config string }

func (c Console) Probe(ctx context.Context) error {
	data, err := spool.Read(c.Config, 256<<10)
	if err != nil {
		return err
	}
	var cfg struct {
		Listen string `json:"web_listen"`
		Origin string `json:"browser_origin"`
		CA     string `json:"server_ca_file"`
	}
	if err = json.Unmarshal(data, &cfg); err != nil {
		return errors.New("server configuration is unreadable")
	}
	origin, err := url.Parse(cfg.Origin)
	if err != nil || origin.Scheme != "https" || origin.Hostname() == "" {
		return errors.New("server has no web address")
	}
	if _, _, err = net.SplitHostPort(cfg.Listen); err != nil {
		return errors.New("server has no web address")
	}
	pool, err := x509.SystemCertPool()
	if err != nil {
		pool = x509.NewCertPool()
	}
	if cfg.CA != "" {
		pem, err := spool.Read(cfg.CA, 64<<10)
		if err != nil || !pool.AppendCertsFromPEM(pem) {
			return errors.New("server authority is unreadable")
		}
	}
	client := http.Client{
		Timeout:       10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12},
			// Always this appliance, whatever the name resolves to.
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, cfg.Listen)
			},
		},
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(cfg.Origin, "/")+"/", nil)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode >= 500 {
		return fmt.Errorf("web interface answers %d", res.StatusCode)
	}
	return nil
}
