package agentsetup

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"

	"filippo.io/age"
)

func testRequest(t *testing.T) Request {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := age.GenerateX25519Identity()
	if err != nil {
		t.Fatal(err)
	}
	return Request{1, string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: der})), identity.Recipient().String()}
}

func TestRequestBlock(t *testing.T) {
	r, other := testRequest(t), testRequest(t)
	text, err := r.Encode()
	if err != nil {
		t.Fatal(err)
	}
	// A browser form sends CRLF and may add blank lines.
	got, err := DecodeRequest("\r\n" + strings.ReplaceAll(text, "\n", "\r\n") + "\r\n")
	if err != nil || got != r || got.Fingerprint() != r.Fingerprint() {
		t.Fatal("block changed", err)
	}
	swapped := r
	swapped.Recipient = other.Recipient
	if swapped.Fingerprint() == r.Fingerprint() || other.Fingerprint() == r.Fingerprint() {
		t.Fatal("fingerprint does not cover both keys")
	}
	block := func(data string) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: requestType, Bytes: []byte(data)}))
	}
	broken := r
	broken.CSR = strings.Replace(r.CSR, "M", "N", 1)
	if _, err := broken.Encode(); err == nil {
		t.Fatal("damaged signature encoded")
	}
	for name, input := range map[string]string{
		"empty": "", "two blocks": text + text, "prefix": "x" + text, "csr only": r.CSR,
		"other fingerprint": text + "Fingerprint: " + other.Fingerprint() + "\n", "second line": text + "Fingerprint: " + r.Fingerprint() + "\nx\n",
		"unknown field": block(`{"format":1,"csr_pem":"","recipient":"","role":"administrator"}`),
		"too long":      text + strings.Repeat("\n", 1) + strings.Repeat("x", MaxRequestBytes),
	} {
		if _, err := DecodeRequest(input); err == nil {
			t.Fatal("accepted:", name)
		}
	}
}
