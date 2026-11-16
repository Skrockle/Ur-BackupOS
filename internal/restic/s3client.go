package restic

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// s3QueryPair is one canonicalized query parameter: the value may be empty and
// the '=' is kept (the MinIO-compatible form).
type s3QueryPair struct {
	Key   string
	Value string
}

// s3URIEncode encodes one query component per the AWS form: unreserved
// characters stay, everything else becomes %XX.
func s3URIEncode(value string) string {
	var b strings.Builder
	for _, r := range []byte(value) {
		if r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.' || r == '_' || r == '~' {
			b.WriteByte(r)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", r)
	}
	return b.String()
}

type s3SignedRequestResult struct {
	CanonicalQuery string
	Headers        map[string]string
}

// s3SignedRequest builds the SigV4 signature for one request: every query pair
// is canonicalized as k=v (an empty value keeps the '='), sorted, URI-encoded,
// and the SAME canonical query is used in the URL (the MinIO-compatible form —
// the SigV4-spec form without '=' fails against the pinned backend with 403).
// The returned headers carry x-amz-date, x-amz-content-sha256, the lowercased
// extra headers and the Authorization; the host is set on the request itself.
func s3SignedRequest(method, host, path string, query []s3QueryPair, extra map[string]string, payload []byte, access, secret string, now time.Time) s3SignedRequestResult {
	pairs := make([][2]string, 0, len(query))
	for _, q := range query {
		pairs = append(pairs, [2]string{s3URIEncode(q.Key), s3URIEncode(q.Value)})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i][0] != pairs[j][0] {
			return pairs[i][0] < pairs[j][0]
		}
		return pairs[i][1] < pairs[j][1]
	})
	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, p[0]+"="+p[1])
	}
	canonicalQuery := strings.Join(parts, "&")
	amzDate := now.UTC().Format("20060102T150405Z")
	datestamp := now.UTC().Format("20060102")
	payloadSum := sha256.Sum256(payload)
	payloadHash := hex.EncodeToString(payloadSum[:])
	headers := map[string]string{
		"x-amz-content-sha256": payloadHash,
		"x-amz-date":           amzDate,
	}
	for k, v := range extra {
		headers[strings.ToLower(k)] = v
	}
	names := make([]string, 0, len(headers))
	for n := range headers {
		names = append(names, n)
	}
	sort.Strings(names)
	canonicalHeaders := ""
	for _, n := range names {
		canonicalHeaders += n + ":" + headers[n] + "\n"
	}
	signedHeaders := strings.Join(names, ";")
	canonicalRequest := strings.Join([]string{method, path, canonicalQuery, canonicalHeaders, signedHeaders, payloadHash}, "\n")
	sum := sha256.Sum256([]byte(canonicalRequest))
	scope := datestamp + "/us-east-1/s3/aws4_request"
	stringToSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, hex.EncodeToString(sum[:])}, "\n")
	hmacFn := func(key, data []byte) []byte {
		mac := hmac.New(sha256.New, key)
		mac.Write(data)
		return mac.Sum(nil)
	}
	kDate := hmacFn([]byte("AWS4"+secret), []byte(datestamp))
	kRegion := hmacFn(kDate, []byte("us-east-1"))
	kService := hmacFn(kRegion, []byte("s3"))
	kSigning := hmacFn(kService, []byte("aws4_request"))
	signature := hex.EncodeToString(hmacFn(kSigning, []byte(stringToSign)))
	headers["Authorization"] = "AWS4-HMAC-SHA256 Credential=" + access + "/" + scope + ", SignedHeaders=" + signedHeaders + ", Signature=" + signature
	return s3SignedRequestResult{CanonicalQuery: canonicalQuery, Headers: headers}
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
		status, body, err = p.request(ctx, "PUT", "/"+bucket, []s3QueryPair{{"object-lock", ""}}, nil,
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
	status, body, err := p.request(ctx, "GET", "/"+bucket, []s3QueryPair{{"object-lock", ""}}, nil, nil)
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
