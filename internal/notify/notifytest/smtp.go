// Package notifytest is a local mail server for tests. It keeps what it
// receives and sends nothing on.
package notifytest

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

// SMTP configures the server before Start.
type SMTP struct {
	Implicit   bool   // TLS from the first byte
	NoStartTLS bool   // do not offer STARTTLS
	Auth       string // offered methods, for example "PLAIN"
	User, Pass string
	RefuseTo   string

	Port  int
	Roots *x509.CertPool

	mu       sync.Mutex
	messages []string
	secrets  []string // what arrived outside TLS
}

// Certificate makes a self-signed certificate for 127.0.0.1.
func Certificate(t testing.TB) (tls.Certificate, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "receiver"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)}, IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign}
	der, err := x509.CreateCertificate(rand.Reader, c, c, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(leaf)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}, pool
}

// Start listens on 127.0.0.1 until the test ends.
func (s *SMTP) Start(t testing.TB) *SMTP {
	t.Helper()
	cert, pool := Certificate(t)
	s.Roots = pool
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	s.Port = l.Addr().(*net.TCPAddr).Port
	config := Config(cert)
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go s.serve(c, config)
		}
	}()
	return s
}

// Messages returns what was delivered so far.
func (s *SMTP) Messages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.messages...)
}

// Unencrypted returns every line that arrived without TLS.
func (s *SMTP) Unencrypted() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return strings.Join(s.secrets, "\n")
}

func (s *SMTP) serve(c net.Conn, config *tls.Config) {
	defer func() { c.Close() }()
	_ = c.SetDeadline(time.Now().Add(20 * time.Second))
	secure := s.Implicit
	if secure {
		c = tls.Server(c, config)
	}
	in := bufio.NewReader(c)
	say := func(line string) { _, _ = c.Write([]byte(line + "\r\n")) }
	read := func() (string, bool) {
		line, err := in.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		if !secure {
			s.mu.Lock()
			s.secrets = append(s.secrets, line)
			s.mu.Unlock()
		}
		return line, err == nil
	}
	decode := func(v string) string { d, _ := base64.StdEncoding.DecodeString(v); return string(d) }
	say("220 receiver")
	signedIn := false
	for {
		line, ok := read()
		if !ok {
			return
		}
		verb, rest, _ := strings.Cut(line, " ")
		switch strings.ToUpper(verb) {
		case "EHLO", "HELO":
			lines := []string{"receiver"}
			if !secure && !s.NoStartTLS {
				lines = append(lines, "STARTTLS")
			}
			if s.Auth != "" {
				lines = append(lines, "AUTH "+s.Auth)
			}
			for i, l := range lines {
				sep := "-"
				if i == len(lines)-1 {
					sep = " "
				}
				say("250" + sep + l)
			}
		case "STARTTLS":
			say("220 go")
			c = tls.Server(c, config)
			in, secure = bufio.NewReader(c), true
		case "AUTH":
			user, pass := "", ""
			if method, first, _ := strings.Cut(rest, " "); strings.EqualFold(method, "LOGIN") {
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Username:")))
				u, _ := read()
				say("334 " + base64.StdEncoding.EncodeToString([]byte("Password:")))
				p, _ := read()
				user, pass = decode(u), decode(p)
			} else if parts := strings.Split(decode(first), "\x00"); len(parts) == 3 {
				user, pass = parts[1], parts[2]
			}
			if user != s.User || pass != s.Pass {
				say("535 wrong password " + pass)
				continue
			}
			signedIn = true
			say("235 ok")
		case "MAIL":
			if s.Auth != "" && !signedIn {
				say("530 sign in first")
				continue
			}
			say("250 ok")
		case "RCPT":
			if s.RefuseTo != "" && strings.Contains(rest, s.RefuseTo) {
				say("550 unknown")
				continue
			}
			say("250 ok")
		case "DATA":
			say("354 go")
			var b strings.Builder
			for {
				l, ok := read()
				if !ok {
					return
				}
				if l == "." {
					break
				}
				b.WriteString(l + "\n")
			}
			s.mu.Lock()
			s.messages = append(s.messages, b.String())
			s.mu.Unlock()
			say("250 kept")
		case "QUIT":
			say("221 bye")
			return
		default:
			say("500 what")
		}
	}
}

// Body decodes the text of a received message.
func Body(message string) string {
	_, body, _ := strings.Cut(message, "\n\n")
	raw, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(strings.TrimSpace(body), "\n", ""))
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(string(raw), "\r\n", "\n")
}

// Config serves the certificate.
func Config(c tls.Certificate) *tls.Config { return &tls.Config{Certificates: []tls.Certificate{c}} }
