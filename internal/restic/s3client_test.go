package restic

import (
	"strings"
	"testing"
	"time"
)

// The provisioner signer canonicalizes every query pair as k=v (an empty value
// keeps the '='), sorted and URI-encoded — the MinIO-compatible form; the
// SigV4-spec form without '=' fails against the pinned backend with 403.
func TestS3SignerCanonicalQueryUsesMinioForm(t *testing.T) {
	result := s3SignedRequest("GET", "127.0.0.1:9110", "/b",
		[]s3QueryPair{{Key: "object-lock"}, {Key: "list-type", Value: "2"}},
		nil, nil, "synthetic-access", "synthetic-secret", time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC))
	if result.CanonicalQuery != "list-type=2&object-lock=" {
		t.Fatalf("canonical query %q, want list-type=2&object-lock=", result.CanonicalQuery)
	}
	if result.Headers["Authorization"] == "" || result.Headers["x-amz-date"] == "" || result.Headers["x-amz-content-sha256"] == "" {
		t.Fatalf("signed headers incomplete: %v", result.Headers)
	}
}

// The bucket-create lock header is part of the signed headers.
func TestS3SignerSignsLockHeader(t *testing.T) {
	result := s3SignedRequest("PUT", "127.0.0.1:9110", "/b", nil,
		map[string]string{"X-Amz-Bucket-Object-Lock-Enabled": "true"}, nil,
		"synthetic-access", "synthetic-secret", time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC))
	authorization := result.Headers["Authorization"]
	if !strings.Contains(authorization, "x-amz-bucket-object-lock-enabled") {
		t.Fatalf("lock header not signed: %s", authorization)
	}
	if !strings.Contains(authorization, "AWS4-HMAC-SHA256 Credential=") || !strings.Contains(authorization, "SignedHeaders=") || !strings.Contains(authorization, "Signature=") {
		t.Fatalf("authorization form: %s", authorization)
	}
}

// The object-lock configuration carries the proven form: no xmlns,
// ObjectLockEnabled and Days (the xmlns or UntilDate variant answers 400).
func TestS3ObjectLockConfigXMLForm(t *testing.T) {
	text := string(s3ObjectLockConfigXML("COMPLIANCE", 1))
	if strings.Contains(text, "xmlns") || strings.Contains(text, "UntilDate") {
		t.Fatalf("object lock XML form: %s", text)
	}
	for _, want := range []string{"<ObjectLockEnabled>Enabled</ObjectLockEnabled>", "<Mode>COMPLIANCE</Mode>", "<Days>1</Days>"} {
		if !strings.Contains(text, want) {
			t.Fatalf("object lock XML form missing %s: %s", want, text)
		}
	}
}
