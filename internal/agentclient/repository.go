package agentclient

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"

	"ur-backupos/internal/restgateway"
)

// Repository forwards native object requests to exactly the bound repository
// of the controller, authenticated only by the agent's client certificate. The
// controller decides every route; the local process sees no address and no key.
// Every request names the execution, because the controller serves only the one
// that currently holds the job.
func (c *Client) Repository(execution string) http.Handler {
	origin, err := url.Parse(c.origin)
	if err != nil {
		return http.NotFoundHandler()
	}
	proxy := &httputil.ReverseProxy{Transport: c.repository, ErrorLog: log.New(io.Discard, "", 0),
		Rewrite: func(p *httputil.ProxyRequest) {
			p.Out.URL = &url.URL{Scheme: origin.Scheme, Host: origin.Host, Path: restgateway.Prefix + c.binding.RepositoryID + p.In.URL.Path}
			p.Out.Host = origin.Host
			p.Out.Header = make(http.Header)
			for _, name := range []string{"Accept", "Range", "Content-Type"} {
				if value := p.In.Header.Get(name); value != "" {
					p.Out.Header.Set(name, value)
				}
			}
			p.Out.Header.Set(restgateway.ExecutionHeader, execution)
			p.Out.Header.Set("User-Agent", "Ur-BackupOS-agent")
			p.Out.Trailer = nil
		},
		ModifyResponse: func(response *http.Response) error {
			if response.StatusCode >= 300 && response.StatusCode < 400 || response.TLS == nil || len(response.TLS.VerifiedChains) == 0 {
				return ErrTransport
			}
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "repository unavailable", http.StatusBadGateway)
		},
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" {
			http.NotFound(w, r)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
		defer cancel()
		stop := context.AfterFunc(c.lifetime, cancel)
		defer stop()
		proxy.ServeHTTP(w, r.WithContext(ctx))
	})
}
