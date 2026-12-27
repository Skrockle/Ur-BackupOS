// Package agentsetup defines the two public documents that connect a computer:
// the request a computer prints and the setup file the server returns. Private
// keys are in neither of them.
package agentsetup

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/url"
	"path/filepath"
	"strings"

	"filippo.io/age"

	"ur-backupos/internal/access"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/strictjson"
)

var (
	ErrRequest = errors.New("computer request rejected")
	ErrSetup   = errors.New("setup file rejected")
)

const (
	requestType = "UR-BACKUPOS COMPUTER"
	// MaxRequestBytes and MaxSetupBytes bound the documents before decoding.
	MaxRequestBytes = 8 << 10
	MaxSetupBytes   = 64 << 10
)

// Request is an untrusted input for the server: it names keys, never an
// identity, a plan or a right.
type Request struct {
	Format    int    `json:"format"`
	CSR       string `json:"csr_pem"`
	Recipient string `json:"recipient"`
}

func (r Request) valid() bool {
	_, ok := parseCSR(r.CSR)
	recipient, err := age.ParseX25519Recipient(r.Recipient)
	return r.Format == 1 && ok && err == nil && recipient.String() == r.Recipient
}

func parseCSR(data string) (*x509.CertificateRequest, bool) {
	raw := bytes.TrimSpace([]byte(data))
	if len(raw) == 0 || bytes.Count(raw, []byte("-----BEGIN ")) != 1 || !bytes.HasPrefix(raw, []byte("-----BEGIN CERTIFICATE REQUEST-----")) {
		return nil, false
	}
	block, rest := pem.Decode(raw)
	if block == nil || block.Type != "CERTIFICATE REQUEST" || len(block.Headers) != 0 || len(bytes.TrimSpace(rest)) != 0 {
		return nil, false
	}
	csr, err := x509.ParseCertificateRequest(block.Bytes)
	if err != nil || csr.CheckSignature() != nil || !access.AllowedPublicKey(csr.PublicKey) {
		return nil, false
	}
	return csr, true
}

// PublicKey is the transport key proven by the signature of the request.
func (r Request) PublicKey() (any, error) {
	csr, ok := parseCSR(r.CSR)
	if !ok {
		return nil, ErrRequest
	}
	return csr.PublicKey, nil
}

// Encode returns the text block for the setup form.
func (r Request) Encode() (string, error) {
	if !r.valid() {
		return "", ErrRequest
	}
	data, err := json.Marshal(r)
	if err != nil {
		return "", ErrRequest
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: requestType, Bytes: data})), nil
}

// DecodeRequest accepts exactly one block.
func DecodeRequest(text string) (Request, error) {
	raw := bytes.TrimSpace([]byte(text))
	if len(raw) == 0 || len(raw) > MaxRequestBytes || bytes.Count(raw, []byte("-----BEGIN ")) != 1 || !bytes.HasPrefix(raw, []byte("-----BEGIN "+requestType+"-----")) {
		return Request{}, ErrRequest
	}
	block, rest := pem.Decode(raw)
	var r Request
	if block == nil || block.Type != requestType || len(block.Headers) != 0 || strictjson.Decode(block.Bytes, &r) != nil || !r.valid() {
		return Request{}, ErrRequest
	}
	// "prepare" prints the fingerprint below the block; both are pasted together.
	if line := string(bytes.TrimSpace(rest)); line != "" && line != "Fingerprint: "+r.Fingerprint() {
		return Request{}, ErrRequest
	}
	return r, nil
}

// Fingerprint is shown on both sides, so a swapped block is visible.
func (r Request) Fingerprint() string {
	csr, ok := parseCSR(r.CSR)
	if !ok {
		return ""
	}
	h := sha256.New()
	h.Write(csr.RawSubjectPublicKeyInfo)
	h.Write([]byte(r.Recipient))
	text := strings.ToUpper(hex.EncodeToString(h.Sum(nil)[:12]))
	var groups []string
	for i := 0; i < len(text); i += 4 {
		groups = append(groups, text[i:i+4])
	}
	return strings.Join(groups, "-")
}

// maxControllers is the limit of agentclient, which checks the list again.
const maxControllers = 4

// Setup is the file for one computer. Token is the only confidential value: it
// works once, for ten minutes and only with the private key of the computer.
type Setup struct {
	Format             int               `json:"format"`
	Fingerprint        string            `json:"fingerprint"`
	ControllerURLs     []string          `json:"controller_urls"`
	ServerCA           string            `json:"server_ca_pem"`
	ClientCA           string            `json:"client_ca_pem"`
	Certificate        string            `json:"certificate_pem"`
	Token              string            `json:"token"`
	AgentID            string            `json:"agent_id"`
	Instance           string            `json:"instance"`
	Binding            agentwire.Binding `json:"binding"`
	NativeRepositoryID string            `json:"native_repository_id"`
	NativeConfigSHA256 string            `json:"native_config_sha256"`
	SourcePath         string            `json:"source_path"`
	LauncherSHA256     string            `json:"launcher_sha256"`
}

func digest(value string) bool {
	data, err := hex.DecodeString(value)
	return err == nil && len(data) == sha256.Size && hex.EncodeToString(data) == value
}

// Validate checks the form only; trust comes from the certificate checks and
// from the person who carries the file.
func (s Setup) Validate() error {
	if len(s.ControllerURLs) == 0 || len(s.ControllerURLs) > maxControllers {
		return ErrSetup
	}
	for _, address := range s.ControllerURLs {
		u, err := url.Parse(address)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Path != "" {
			return ErrSetup
		}
	}
	if s.Format != 1 || s.Fingerprint == "" || s.Token == "" || len(s.Token) > 128 || !identifiers.Valid(s.AgentID) || !backuptags.ValidRandom(s.Instance) || !s.Binding.Valid() || len(s.Binding.PolicyIDs) != 1 || !digest(s.NativeRepositoryID) || !digest(s.NativeConfigSHA256) || !digest(s.LauncherSHA256) {
		return ErrSetup
	}
	if !filepath.IsAbs(s.SourcePath) || filepath.Clean(s.SourcePath) != s.SourcePath || s.SourcePath == string(filepath.Separator) || strings.ContainsAny(s.SourcePath, "\r\n\x00") {
		return ErrSetup
	}
	for _, ca := range []string{s.ServerCA, s.ClientCA} {
		if len(ca) > 16<<10 || !x509.NewCertPool().AppendCertsFromPEM([]byte(ca)) {
			return ErrSetup
		}
	}
	return nil
}

func DecodeSetup(data []byte) (Setup, error) {
	var s Setup
	if len(data) == 0 || len(data) > MaxSetupBytes || strictjson.Decode(data, &s) != nil || s.Validate() != nil {
		return Setup{}, ErrSetup
	}
	return s, nil
}
