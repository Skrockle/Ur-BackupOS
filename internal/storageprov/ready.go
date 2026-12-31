package storageprov

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"os"
	"time"
)

// AwaitEngine waits until the storage engine answers for the first time.
// systemd reports it as started while it still refuses everything with 503.
// The question carries no credentials; a refusal for that reason is an answer.
// caPath is read anew every time: the engine creates it on its first start.
func AwaitEngine(ctx context.Context, endpoint, caPath string, limit, pause time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		if engineAnswers(ctx, endpoint, caPath) {
			return nil
		}
		select {
		case <-ctx.Done():
			return errors.New("storage service does not answer")
		case <-time.After(pause):
		}
	}
}

func engineAnswers(ctx context.Context, endpoint, caPath string) bool {
	ca, err := os.ReadFile(caPath)
	pool := x509.NewCertPool()
	if err != nil || !pool.AppendCertsFromPEM(ca) {
		return false
	}
	client := &http.Client{
		Timeout:       5 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}, DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/", nil)
	if err != nil {
		return false
	}
	answer, err := client.Do(r)
	if err != nil {
		return false
	}
	answer.Body.Close()
	return answer.StatusCode < http.StatusInternalServerError
}
