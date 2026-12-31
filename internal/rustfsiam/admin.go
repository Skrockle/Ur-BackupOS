// Package rustfsiam manages the per-source RustFS identities of the S3
// backend: one user with one append-only policy per source (SEC-007). It
// talks only to the documented RustFS admin path /rustfs/admin/v3 with the
// maintenance identity and never prints or logs a key.
package rustfsiam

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
	"os"
	"strings"
	"time"

	"ur-backupos/internal/s3sign"
)

const adminPrefix = "/rustfs/admin/v3"

// ErrAdmin is the fail-closed answer for any unexpected admin response. The
// message carries the HTTP status and a short engine reason, never a key.
var ErrAdmin = errors.New("rustfs admin request rejected")

// Admin is a client for the RustFS admin API under one maintenance identity.
type Admin struct {
	endpoint, host string
	access, secret string
	client         *http.Client
}

// NewAdmin binds the client to the pinned TLS endpoint (https://host[:port])
// and trusts only the CA in caPath. httpClient replaces the transport in tests.
func NewAdmin(endpoint, caPath string, access, secret []byte, httpClient *http.Client) (*Admin, error) {
	host, ok := strings.CutPrefix(endpoint, "https://")
	if !ok || host == "" || strings.ContainsAny(host, "@/ \t\r\n\x00") || len(access) < 1 || len(secret) < 1 {
		return nil, ErrAdmin
	}
	if httpClient == nil {
		pem, err := os.ReadFile(caPath)
		if err != nil {
			return nil, err
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, ErrAdmin
		}
		httpClient = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}}, Timeout: 30 * time.Second}
	}
	return &Admin{endpoint: endpoint, host: host, access: string(access), secret: string(secret), client: httpClient}, nil
}

func (a *Admin) do(ctx context.Context, method, op string, query []s3sign.Pair, payload []byte) (int, []byte, error) {
	return a.request(ctx, method, adminPrefix+"/"+op, query, payload)
}

func (a *Admin) request(ctx context.Context, method, path string, query []s3sign.Pair, payload []byte) (int, []byte, error) {
	signed := s3sign.Sign(method, a.host, path, query, nil, payload, a.access, a.secret, time.Now().UTC())
	target := a.endpoint + path
	if signed.CanonicalQuery != "" {
		target += "?" + signed.CanonicalQuery
	}
	req, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, err
	}
	req.Host = a.host
	for k, v := range signed.Headers {
		req.Header.Set(http.CanonicalHeaderKey(k), v)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, body, err
}

// expectOK maps anything but 200 to ErrAdmin with the status and a bounded,
// printable engine reason.
func expectOK(op string, status int, body []byte, err error) error {
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrAdmin, op, err)
	}
	if status != http.StatusOK {
		return &StatusError{Op: op, Status: status, reason: reason(body)}
	}
	return nil
}

// StatusError is an ErrAdmin with the operation and the HTTP status. Its text
// carries the engine reason, which may quote a request; Op and Status never do.
type StatusError struct {
	Op     string
	Status int
	reason string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%v: %s: HTTP %d: %s", ErrAdmin, e.Op, e.Status, e.reason)
}
func (e *StatusError) Unwrap() error { return ErrAdmin }

func reason(body []byte) string {
	if len(body) > 160 {
		body = body[:160]
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r > 0x7e {
			return ' '
		}
		return r
	}, string(body))
}

// Policies reads all canned policies by name.
func (a *Admin) Policies(ctx context.Context) (map[string]json.RawMessage, error) {
	status, body, err := a.do(ctx, http.MethodGet, "list-canned-policies", nil, nil)
	if err = expectOK("list-canned-policies", status, body, err); err != nil {
		return nil, err
	}
	var policies map[string]json.RawMessage
	if json.Unmarshal(body, &policies) != nil || policies == nil {
		return nil, fmt.Errorf("%w: list-canned-policies: unreadable answer", ErrAdmin)
	}
	return policies, nil
}

// PolicyExists reports whether a canned policy with this name exists.
func (a *Admin) PolicyExists(ctx context.Context, name string) (bool, error) {
	policies, err := a.Policies(ctx)
	_, ok := policies[name]
	return ok, err
}

// AddPolicy stores a canned policy document under name.
func (a *Admin) AddPolicy(ctx context.Context, name string, document []byte) error {
	status, body, err := a.do(ctx, http.MethodPut, "add-canned-policy", []s3sign.Pair{{Key: "name", Value: name}}, document)
	return expectOK("add-canned-policy", status, body, err)
}

// RemovePolicy deletes the canned policy name.
func (a *Admin) RemovePolicy(ctx context.Context, name string) error {
	status, body, err := a.do(ctx, http.MethodDelete, "remove-canned-policy", []s3sign.Pair{{Key: "name", Value: name}}, nil)
	return expectOK("remove-canned-policy", status, body, err)
}

// Users reads all users with the policy bound to each; an empty value means
// a user without a policy.
func (a *Admin) Users(ctx context.Context) (map[string]string, error) {
	status, body, err := a.do(ctx, http.MethodGet, "list-users", nil, nil)
	if err = expectOK("list-users", status, body, err); err != nil {
		return nil, err
	}
	var users map[string]struct {
		PolicyName string `json:"policyName"`
	}
	if json.Unmarshal(body, &users) != nil || users == nil {
		return nil, fmt.Errorf("%w: list-users: unreadable answer", ErrAdmin)
	}
	out := make(map[string]string, len(users))
	for key, user := range users {
		out[key] = user.PolicyName
	}
	return out, nil
}

// UserExists reports whether a user with this access key exists, from the
// engine's user list.
func (a *Admin) UserExists(ctx context.Context, accessKey string) (bool, error) {
	users, err := a.Users(ctx)
	_, ok := users[accessKey]
	return ok, err
}

// AddUser creates an enabled user. On the /rustfs admin path the body is
// plain JSON; only the MinIO-compatible path expects an encrypted payload.
func (a *Admin) AddUser(ctx context.Context, accessKey string, secretKey []byte) error {
	payload, err := json.Marshal(struct {
		SecretKey string `json:"secretKey"`
		Status    string `json:"status"`
	}{string(secretKey), "enabled"})
	if err != nil {
		return err
	}
	defer clear(payload)
	status, body, err := a.do(ctx, http.MethodPut, "add-user", []s3sign.Pair{{Key: "accessKey", Value: accessKey}}, payload)
	return expectOK("add-user", status, body, err)
}

// RemoveUser deletes the user with this access key.
func (a *Admin) RemoveUser(ctx context.Context, accessKey string) error {
	status, body, err := a.do(ctx, http.MethodDelete, "remove-user", []s3sign.Pair{{Key: "accessKey", Value: accessKey}}, nil)
	return expectOK("remove-user", status, body, err)
}

// AttachPolicy binds the canned policy to the user.
func (a *Admin) AttachPolicy(ctx context.Context, accessKey, policy string) error {
	status, body, err := a.do(ctx, http.MethodPut, "set-user-or-group-policy", []s3sign.Pair{{Key: "policyName", Value: policy}, {Key: "userOrGroup", Value: accessKey}, {Key: "isGroup", Value: "false"}}, nil)
	return expectOK("set-user-or-group-policy", status, body, err)
}

// UserPolicy reads the policy the engine reports for the user.
func (a *Admin) UserPolicy(ctx context.Context, accessKey string) (string, error) {
	status, body, err := a.do(ctx, http.MethodGet, "user-info", []s3sign.Pair{{Key: "accessKey", Value: accessKey}}, nil)
	if err = expectOK("user-info", status, body, err); err != nil {
		return "", err
	}
	var info struct {
		PolicyName string `json:"policyName"`
		Status     string `json:"status"`
	}
	if json.Unmarshal(body, &info) != nil {
		return "", fmt.Errorf("%w: user-info: unreadable answer", ErrAdmin)
	}
	if info.Status != "enabled" {
		return "", fmt.Errorf("%w: user-info: user not enabled", ErrAdmin)
	}
	return info.PolicyName, nil
}

// SetBucketQuota sets a hard quota in bytes on the bucket.
func (a *Admin) SetBucketQuota(ctx context.Context, bucket string, bytes uint64) error {
	payload, err := json.Marshal(struct {
		Quota     uint64 `json:"quota"`
		QuotaType string `json:"quota_type"`
	}{bytes, "HARD"})
	if err != nil {
		return err
	}
	status, body, err := a.do(ctx, http.MethodPut, "quota/"+bucket, nil, payload)
	return expectOK("set quota", status, body, err)
}

// ClearBucketQuota removes the bucket quota.
func (a *Admin) ClearBucketQuota(ctx context.Context, bucket string) error {
	status, body, err := a.do(ctx, http.MethodDelete, "quota/"+bucket, nil, nil)
	return expectOK("clear quota", status, body, err)
}

// BucketQuota reads the hard quota in bytes; zero means no quota.
func (a *Admin) BucketQuota(ctx context.Context, bucket string) (uint64, error) {
	status, body, err := a.do(ctx, http.MethodGet, "quota/"+bucket, nil, nil)
	if err = expectOK("get quota", status, body, err); err != nil {
		return 0, err
	}
	var q struct {
		Quota *uint64 `json:"quota"`
	}
	if json.Unmarshal(body, &q) != nil {
		return 0, fmt.Errorf("%w: get quota: unreadable answer", ErrAdmin)
	}
	if q.Quota == nil {
		return 0, nil
	}
	return *q.Quota, nil
}

// DisksComplete reports whether the engine has every configured disk online.
func (a *Admin) DisksComplete(ctx context.Context) (bool, error) {
	status, body, err := a.do(ctx, http.MethodGet, "info", nil, nil)
	if err = expectOK("info", status, body, err); err != nil {
		return false, err
	}
	var answer struct {
		Info struct {
			Backend struct {
				Online  *int `json:"onlineDisks"`
				Offline *int `json:"offlineDisks"`
				Unknown int  `json:"unknownDisks"`
			} `json:"backend"`
		} `json:"info"`
	}
	b := &answer.Info.Backend
	if json.Unmarshal(body, &answer) != nil || b.Online == nil || b.Offline == nil {
		return false, fmt.Errorf("%w: info: unreadable answer", ErrAdmin)
	}
	return *b.Online > 0 && *b.Offline == 0 && b.Unknown == 0, nil
}
