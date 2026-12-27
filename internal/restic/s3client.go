package restic

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/s3sign"
)

// s3QueryPair is one canonicalized query parameter (see s3sign.Pair).
type s3QueryPair = s3sign.Pair

func s3URIEncode(value string) string { return s3sign.URIEncode(value) }

type s3SignedRequestResult = s3sign.Result

// s3SignedRequest builds the SigV4 signature for one request (see s3sign.Sign).
func s3SignedRequest(method, host, path string, query []s3QueryPair, extra map[string]string, payload []byte, access, secret string, now time.Time) s3SignedRequestResult {
	return s3sign.Sign(method, host, path, query, extra, payload, access, secret, now)
}

// s3ObjectLockConfigXML carries the proven form (RustFS 1.0.5): without xmlns,
// with ObjectLockEnabled and <Days> — the namespace or UntilDate variant
// answers 400 MalformedXML.
func s3ObjectLockConfigXML(mode string, days int) []byte {
	return []byte("<ObjectLockConfiguration><ObjectLockEnabled>Enabled</ObjectLockEnabled>" +
		"<Rule><DefaultRetention><Mode>" + mode + "</Mode><Days>" + strconv.Itoa(days) + "</Days></DefaultRetention>" +
		"</Rule></ObjectLockConfiguration>")
}

// s3XMLText extracts the text of the first element with the given local name
// (namespace-agnostic).
func s3XMLText(body []byte, tag string) (string, bool) {
	decoder := xml.NewDecoder(bytes.NewReader(body))
	for {
		token, err := decoder.Token()
		if err != nil {
			return "", false
		}
		if start, ok := token.(xml.StartElement); ok && start.Name.Local == tag {
			var text string
			if err := decoder.DecodeElement(&text, &start); err != nil {
				return "", false
			}
			return strings.TrimSpace(text), true
		}
	}
}

// s3Truncate bounds one error body for a mapped error message.
func s3Truncate(body []byte) string {
	if len(body) > 120 {
		return string(body[:120])
	}
	return string(body)
}

// s3Provisioner provisions the per-source bucket with the object-lock contract
// from the immutable binding. It talks to the pinned TLS endpoint with the
// adapter owner's credentials (the maintenance authority per the
// Nutzerentscheidung from 15.11.) and fails closed on any unexpected response.
type s3Provisioner struct {
	endpoint, caPath, access, secret string
	httpClient                       *http.Client
}

func newS3Provisioner(b Binding, access, secret []byte) (*s3Provisioner, error) {
	if !s3Repository(b) || b.S3ObjectLock == nil || !s3ObjectLockContractValid(*b.S3ObjectLock) {
		return nil, ErrUnavailable
	}
	if len(access) < 1 || len(secret) < 1 {
		return nil, ErrIdentity
	}
	return &s3Provisioner{endpoint: b.Endpoint, caPath: b.CACertPath, access: string(access), secret: string(secret)}, nil
}

func (p *s3Provisioner) client() (*http.Client, error) {
	if p.httpClient != nil {
		return p.httpClient, nil
	}
	caPool := x509.NewCertPool()
	pem, err := os.ReadFile(p.caPath)
	if err != nil {
		return nil, err
	}
	if !caPool.AppendCertsFromPEM(pem) {
		return nil, ErrUnavailable
	}
	p.httpClient = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: caPool}}, Timeout: 30 * time.Second}
	return p.httpClient, nil
}

func (p *s3Provisioner) request(ctx context.Context, method, path string, query []s3QueryPair, extra map[string]string, payload []byte) (int, []byte, error) {
	client, err := p.client()
	if err != nil {
		return 0, nil, err
	}
	host := strings.TrimPrefix(strings.TrimPrefix(p.endpoint, "https://"), "http://")
	signed := s3SignedRequest(method, host, path, query, extra, payload, p.access, p.secret, time.Now().UTC())
	target := p.endpoint + path
	if signed.CanonicalQuery != "" {
		target += "?" + signed.CanonicalQuery
	}
	request, err := http.NewRequestWithContext(ctx, method, target, bytes.NewReader(payload))
	if err != nil {
		return 0, nil, err
	}
	request.Host = host
	for k, v := range signed.Headers {
		request.Header.Set(http.CanonicalHeaderKey(k), v)
	}
	response, err := client.Do(request)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<16))
	if err != nil {
		return response.StatusCode, nil, err
	}
	return response.StatusCode, body, nil
}

// bucketExists probes the bucket with a HEAD: a 200 accepts the bucket, a 404
// reports it missing; anything else is an error (fail-closed).
func (p *s3Provisioner) bucketExists(ctx context.Context, bucket string) (bool, error) {
	status, body, err := p.request(ctx, "HEAD", "/"+bucket, nil, nil, nil)
	if err != nil {
		return false, err
	}
	switch status {
	case 200:
		return true, nil
	case 404:
		return false, nil
	}
	return false, fmt.Errorf("bucket probe %s: HTTP %d: %s", bucket, status, s3Truncate(body))
}

// provision ensures the contracted bucket protection: a missing bucket is
// created with the object-lock header and the contracted default retention; an
// existing bucket must already carry the contracted lock. Any mismatch fails
// closed (the qualified protection is never silently skipped).
func (p *s3Provisioner) provision(ctx context.Context, bucket string, contract *S3ObjectLockContract) error {
	exists, err := p.bucketExists(ctx, bucket)
	if err != nil {
		return err
	}
	if !exists {
		status, body, err := p.request(ctx, "PUT", "/"+bucket, nil,
			map[string]string{"x-amz-bucket-object-lock-enabled": "true"}, nil)
		if err != nil {
			return err
		}
		if status != 200 {
			return fmt.Errorf("bucket create with lock header: HTTP %d: %s", status, s3Truncate(body))
		}
		status, body, err = p.request(ctx, "PUT", "/"+bucket, []s3QueryPair{{Key: "object-lock"}}, nil,
			s3ObjectLockConfigXML(contract.Mode, contract.Days))
		if err != nil {
			return err
		}
		if status != 200 {
			return fmt.Errorf("object lock configuration: HTTP %d: %s", status, s3Truncate(body))
		}
	}
	return p.verifyLock(ctx, bucket, contract)
}

// verifyLock reads the object-lock configuration and enforces the contract.
func (p *s3Provisioner) verifyLock(ctx context.Context, bucket string, contract *S3ObjectLockContract) error {
	status, body, err := p.request(ctx, "GET", "/"+bucket, []s3QueryPair{{Key: "object-lock"}}, nil, nil)
	if err != nil {
		return err
	}
	if status != 200 {
		return fmt.Errorf("object lock config for %s: HTTP %d: %s", bucket, status, s3Truncate(body))
	}
	mode, _ := s3XMLText(body, "Mode")
	daysText, ok := s3XMLText(body, "Days")
	if mode != contract.Mode || !ok {
		return fmt.Errorf("object lock mismatch for %s: Mode=%q Days=%q, want %s/%d", bucket, mode, daysText, contract.Mode, contract.Days)
	}
	days, err := strconv.Atoi(daysText)
	if err != nil || days != contract.Days {
		return fmt.Errorf("object lock mismatch for %s: Days=%q, want %d", bucket, daysText, contract.Days)
	}
	return nil
}

// ProvisionS3Bucket creates or verifies one per-source bucket with the
// contracted object lock under the maintenance identity. It is the same
// fail-closed path the adapter owner runs at initialization: a missing bucket
// is created with the lock, an existing one must already carry the contract.
func ProvisionS3Bucket(ctx context.Context, endpoint, caPath string, access, secret []byte, bucket string, contract S3ObjectLockContract) error {
	if !s3EndpointValid(endpoint) || !s3BucketValid(bucket) || !s3ObjectLockContractValid(contract) || len(access) < 1 || len(secret) < 1 {
		return ErrUnavailable
	}
	p := &s3Provisioner{endpoint: endpoint, caPath: caPath, access: string(access), secret: string(secret)}
	return p.provision(ctx, bucket, &contract)
}

// ErrS3BucketInUse and ErrS3BucketLock name why an existing bucket is refused.
var (
	ErrS3BucketInUse = errors.New("bucket already holds data")
	ErrS3BucketLock  = errors.New("bucket lacks the contracted object lock")
)

// EnsureS3Bucket is ProvisionS3Bucket for a resumable owner: it also finishes
// a bucket whose creation was interrupted before the retention rule was set.
// With requireEmpty an existing bucket must hold no object version at all, so
// a foreign bucket under the same name is never adopted. A bucket without the
// rule is only completed while it is empty: objects written before the rule
// would stay unprotected.
func EnsureS3Bucket(ctx context.Context, endpoint, caPath string, access, secret []byte, bucket string, contract S3ObjectLockContract, requireEmpty bool) error {
	if !s3EndpointValid(endpoint) || !s3BucketValid(bucket) || !s3ObjectLockContractValid(contract) || len(access) < 1 || len(secret) < 1 {
		return ErrUnavailable
	}
	p := &s3Provisioner{endpoint: endpoint, caPath: caPath, access: string(access), secret: string(secret)}
	return p.ensure(ctx, bucket, &contract, requireEmpty)
}

func (p *s3Provisioner) ensure(ctx context.Context, bucket string, contract *S3ObjectLockContract, requireEmpty bool) error {
	exists, err := p.bucketExists(ctx, bucket)
	if err != nil {
		return err
	}
	if !exists {
		return p.provision(ctx, bucket, contract)
	}
	status, body, err := p.request(ctx, "GET", "/"+bucket, []s3QueryPair{{Key: "object-lock"}}, nil, nil)
	if err != nil {
		return err
	}
	enabled, _ := s3XMLText(body, "ObjectLockEnabled")
	if status != 200 || enabled != "Enabled" {
		return ErrS3BucketLock
	}
	_, ruled := s3XMLText(body, "Mode")
	if !ruled || requireEmpty {
		if err = p.verifyEmpty(ctx, bucket); err != nil {
			return err
		}
	}
	if !ruled {
		status, _, err = p.request(ctx, "PUT", "/"+bucket, []s3QueryPair{{Key: "object-lock"}}, nil,
			s3ObjectLockConfigXML(contract.Mode, contract.Days))
		if err != nil {
			return err
		}
		if status != 200 {
			return fmt.Errorf("object lock configuration: HTTP %d", status)
		}
	}
	if err = p.verifyLock(ctx, bucket, contract); err != nil {
		return ErrS3BucketLock
	}
	return nil
}

// verifyEmpty lists object versions and delete markers, not only current
// objects: hidden versions are data too.
func (p *s3Provisioner) verifyEmpty(ctx context.Context, bucket string) error {
	status, body, err := p.request(ctx, "GET", "/"+bucket, []s3QueryPair{{Key: "versions"}, {Key: "max-keys", Value: "1"}}, nil, nil)
	if err != nil {
		return err
	}
	truncated, listed := s3XMLText(body, "IsTruncated")
	if status != 200 || !listed {
		return fmt.Errorf("list versions of %s: HTTP %d", bucket, status)
	}
	_, version := s3XMLText(body, "VersionId")
	_, key := s3XMLText(body, "Key")
	if truncated != "false" || version || key {
		return ErrS3BucketInUse
	}
	return nil
}
