// Package s3sign signs S3 and RustFS admin requests with AWS SigV4 in the
// MinIO-compatible form proven against the pinned backend.
package s3sign

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"
)

// Pair is one canonicalized query parameter: the value may be empty and
// the '=' is kept (the MinIO-compatible form).
type Pair struct {
	Key   string
	Value string
}

// URIEncode encodes one query component per the AWS form: unreserved
// characters stay, everything else becomes %XX.
func URIEncode(value string) string {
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

type Result struct {
	CanonicalQuery string
	Headers        map[string]string
}

// Sign builds the SigV4 signature for one request: every query pair
// is canonicalized as k=v (an empty value keeps the '='), sorted, URI-encoded,
// and the SAME canonical query is used in the URL (the MinIO-compatible form —
// the SigV4-spec form without '=' fails against the pinned backend with 403).
// The returned headers carry x-amz-date, x-amz-content-sha256, the lowercased
// extra headers and the Authorization; the host is set on the request itself.
func Sign(method, host, path string, query []Pair, extra map[string]string, payload []byte, access, secret string, now time.Time) Result {
	payloadSum := sha256.Sum256(payload)
	return SignDigest(method, host, path, query, extra, hex.EncodeToString(payloadSum[:]), access, secret, now)
}

// SignDigest is Sign for a streamed payload whose SHA-256 (lowercase hex) is
// already known. The caller must send exactly that payload.
func SignDigest(method, host, path string, query []Pair, extra map[string]string, payloadHash, access, secret string, now time.Time) Result {
	pairs := make([][2]string, 0, len(query))
	for _, q := range query {
		pairs = append(pairs, [2]string{URIEncode(q.Key), URIEncode(q.Value)})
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
	return Result{CanonicalQuery: canonicalQuery, Headers: headers}
}
