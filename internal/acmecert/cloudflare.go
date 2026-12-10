package acmecert

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Cloudflare publishes the challenge record through the Cloudflare API v4
// (POST/DELETE /zones/{zone_id}/dns_records, bearer token). The token should
// be limited to "DNS Edit" on exactly this zone. It is read from a private
// file and never logged.
type Cloudflare struct {
	zone, token, base string
	http              *http.Client
	mu                sync.Mutex
	records           map[string]string // fqdn+value -> record id
}

// NewCloudflare reads the token file of the configuration.
func NewCloudflare(c DNSConfig) (*Cloudflare, error) {
	if c.Provider != "cloudflare" {
		return nil, errConfig
	}
	data, err := readOwnerOnly(c.TokenFile, 4<<10)
	if err != nil {
		return nil, errors.New("DNS token file unavailable")
	}
	token := strings.TrimSpace(string(data))
	clear(data)
	if token == "" || strings.ContainsAny(token, " \r\n\t") {
		return nil, errors.New("DNS token file rejected")
	}
	return &Cloudflare{zone: c.ZoneID, token: token, base: "https://api.cloudflare.com/client/v4", http: &http.Client{Timeout: 20 * time.Second}, records: map[string]string{}}, nil
}

type cloudflareAnswer struct {
	Success bool `json:"success"`
	Result  struct {
		ID string `json:"id"`
	} `json:"result"`
}

func (c *Cloudflare) call(ctx context.Context, method, path string, body any) (cloudflareAnswer, error) {
	var answer cloudflareAnswer
	var reader io.Reader
	if body != nil {
		data, _ := json.Marshal(body)
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, reader)
	if err != nil {
		return answer, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		return answer, errors.New("DNS provider unreachable")
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	if res.StatusCode/100 != 2 || json.Unmarshal(data, &answer) != nil || !answer.Success {
		return answer, errors.New("DNS provider rejected the request")
	}
	return answer, nil
}

func (c *Cloudflare) Present(ctx context.Context, fqdn, value string) error {
	answer, err := c.call(ctx, http.MethodPost, "/zones/"+c.zone+"/dns_records", map[string]any{"type": "TXT", "name": strings.TrimSuffix(fqdn, "."), "content": value, "ttl": 60})
	if err != nil {
		return err
	}
	if answer.Result.ID == "" || strings.Trim(answer.Result.ID, "0123456789abcdef") != "" {
		return errors.New("DNS provider returned no record id")
	}
	c.mu.Lock()
	c.records[fqdn+"\x00"+value] = answer.Result.ID
	c.mu.Unlock()
	return nil
}

func (c *Cloudflare) CleanUp(ctx context.Context, fqdn, value string) error {
	c.mu.Lock()
	id := c.records[fqdn+"\x00"+value]
	delete(c.records, fqdn+"\x00"+value)
	c.mu.Unlock()
	if id == "" {
		return nil
	}
	_, err := c.call(ctx, http.MethodDelete, "/zones/"+c.zone+"/dns_records/"+id, nil)
	return err
}
