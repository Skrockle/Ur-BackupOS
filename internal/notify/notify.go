// Package notify sends short messages by mail and webhook
// (docs/architecture/2026-12-27-notifications.md). It connects only to the
// configured address, checks certificates and never returns what the other
// side said: answers may repeat credentials or carry foreign text.
package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/smtp"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	StartTLS = "starttls"
	TLS      = "tls"
	// Plain is only for a relay that asks for no sign-in.
	Plain = "none"

	maxRecipients = 10
	maxURL        = 2048
)

// Failure names what went wrong; it is safe to show and to log.
type Failure string

func (f Failure) Error() string { return "notification: " + string(f) }

const (
	FailedConnect   Failure = "connect"   // name, network, refused, address not allowed
	FailedTLS       Failure = "tls"       // no encryption offered or certificate not trusted
	FailedLogin     Failure = "login"     // sign-in refused or not offered
	FailedAddress   Failure = "address"   // sender or recipient refused
	FailedRejected  Failure = "rejected"  // any other refusal
	FailedMalformed Failure = "malformed" // settings cannot be used
)

// Mail is where and how mail is delivered. The password is kept apart.
type Mail struct {
	Host     string   `json:"host"`
	Port     int      `json:"port"`
	Security string   `json:"security"`
	User     string   `json:"user,omitempty"`
	From     string   `json:"from"`
	To       []string `json:"to"`
}

var hostName = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,62}[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$`)

func validHost(h string) bool {
	if a, err := netip.ParseAddr(h); err == nil {
		return a.Zone() == ""
	}
	return len(h) <= 253 && hostName.MatchString(h)
}

// address accepts a bare ASCII address only, so nothing reaches a header or
// an SMTP command that could end the line.
func address(a string) bool {
	if len(a) > 254 || strings.ContainsFunc(a, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return false
	}
	p, err := mail.ParseAddress(a)
	return err == nil && p.Name == "" && p.Address == a && !strings.ContainsAny(a, `<>"(),;:\`)
}

// ValidAddress tells whether a mail can go to this address.
func ValidAddress(a string) bool { return address(a) }

// Check tells whether the settings can be used at all.
func (m Mail) Check() error {
	user := len(m.User) <= 254 && !strings.ContainsFunc(m.User, func(r rune) bool { return r < ' ' || r == 0x7f })
	if !validHost(m.Host) || m.Port < 1 || m.Port > 65535 || !user || !address(m.From) || len(m.To) == 0 || len(m.To) > maxRecipients || !slices.Contains([]string{StartTLS, TLS, Plain}, m.Security) || m.Security == Plain && m.User != "" {
		return FailedMalformed
	}
	for i, to := range m.To {
		if !address(to) || slices.Contains(m.To[:i], to) {
			return FailedMalformed
		}
	}
	return nil
}

// CheckHook accepts an HTTPS address. It usually carries its secret in the
// path, so callers treat all of it as one.
func CheckHook(raw string) (host string, err error) {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > maxURL || strings.ContainsFunc(raw, func(r rune) bool { return r <= ' ' || r > '~' }) || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Opaque != "" || !validHost(u.Hostname()) {
		return "", FailedMalformed
	}
	if p := u.Port(); p != "" {
		if n, err := strconv.Atoi(p); err != nil || n < 1 || n > 65535 {
			return "", FailedMalformed
		}
	}
	return u.Host, nil
}

// Message is what is sent. Text uses plain line breaks.
type Message struct {
	Subject string
	Text    string
	Device  string
	At      time.Time
	Events  []Event
}

// Event is the machine-readable part of a webhook call.
type Event struct {
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
}

// Sender delivers messages. The zero value is what the product uses; the
// fields exist for tests against a local receiver.
type Sender struct {
	Roots    *x509.CertPool
	Loopback bool
}

// dial refuses addresses of the appliance itself, checked after the name was
// resolved: a webhook must not reach services that trust local callers.
func (s Sender) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 10 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		ip := ap.Addr().Unmap()
		if ip.IsLoopback() && s.Loopback {
			return nil
		}
		if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() || ownAddress(ip) {
			return errors.New("address not allowed")
		}
		return nil
	}}
	return d.DialContext(ctx, network, addr)
}

func ownAddress(ip netip.Addr) bool {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return true
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			if own, ok := netip.AddrFromSlice(n.IP); ok && own.Unmap() == ip {
				return true
			}
		}
	}
	return false
}

func (s Sender) tls(host string) *tls.Config {
	return &tls.Config{ServerName: host, RootCAs: s.Roots, MinVersion: tls.VersionTLS12}
}

// tlsFailure separates a bad certificate from a broken connection.
func tlsFailure(err error) Failure {
	var verify *tls.CertificateVerificationError
	var header tls.RecordHeaderError
	var alert tls.AlertError
	if errors.As(err, &verify) || errors.As(err, &header) || errors.As(err, &alert) {
		return FailedTLS
	}
	return FailedConnect
}

// SendMail delivers one message. Either every recipient was accepted or the
// message was not sent.
func (s Sender) SendMail(ctx context.Context, m Mail, password string, msg Message) error {
	if err := m.Check(); err != nil {
		return err
	}
	conn, err := s.dial(ctx, "tcp", net.JoinHostPort(m.Host, strconv.Itoa(m.Port)))
	if err != nil {
		return FailedConnect
	}
	defer conn.Close()
	if end, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(end)
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	if m.Security == TLS {
		secure := tls.Client(conn, s.tls(m.Host))
		if err = secure.HandshakeContext(ctx); err != nil {
			return tlsFailure(err)
		}
		conn = secure
	}
	c, err := smtp.NewClient(conn, m.Host)
	if err != nil {
		return FailedConnect
	}
	name := "localhost"
	if hostName.MatchString(msg.Device) {
		name = msg.Device
	}
	if c.Hello(name) != nil {
		return FailedRejected
	}
	if m.Security == StartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return FailedTLS
		}
		if c.StartTLS(s.tls(m.Host)) != nil {
			return FailedTLS
		}
	}
	if m.User != "" {
		// net/smtp and loginAuth both refuse an unencrypted connection.
		offered, methods := c.Extension("AUTH")
		var auth smtp.Auth = smtp.PlainAuth("", m.User, password, m.Host)
		if list := strings.Fields(strings.ToUpper(methods)); !slices.Contains(list, "PLAIN") && slices.Contains(list, "LOGIN") {
			auth = &loginAuth{user: m.User, password: password}
		}
		if !offered || c.Auth(auth) != nil {
			return FailedLogin
		}
	}
	if c.Mail(m.From) != nil {
		return FailedAddress
	}
	for _, to := range m.To {
		if c.Rcpt(to) != nil {
			return FailedAddress
		}
	}
	w, err := c.Data()
	if err != nil {
		return FailedRejected
	}
	if _, err = w.Write(m.compose(name, msg)); err != nil {
		return FailedConnect
	}
	if w.Close() != nil {
		return FailedRejected
	}
	// The server has the message; how it says goodbye does not matter.
	_ = c.Quit()
	return nil
}

func (m Mail) compose(name string, msg Message) []byte {
	var b bytes.Buffer
	line := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	line("From", m.From)
	line("To", strings.Join(m.To, ", "))
	line("Subject", mime.QEncoding.Encode("utf-8", clean(msg.Subject)))
	line("Date", msg.At.Format(time.RFC1123Z))
	line("Message-ID", "<"+rand.Text()+"@"+name+">")
	line("Auto-Submitted", "auto-generated")
	line("MIME-Version", "1.0")
	line("Content-Type", "text/plain; charset=utf-8")
	line("Content-Transfer-Encoding", "base64")
	b.WriteString("\r\n")
	body := base64.StdEncoding.EncodeToString([]byte(strings.ReplaceAll(msg.Text, "\n", "\r\n")))
	for len(body) > 76 {
		b.WriteString(body[:76] + "\r\n")
		body = body[76:]
	}
	b.WriteString(body + "\r\n")
	return b.Bytes()
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return ' '
		}
		return r
	}, s)
}

// loginAuth is for servers that offer only LOGIN.
type loginAuth struct {
	user, password string
	step           int
}

func (a *loginAuth) Start(info *smtp.ServerInfo) (string, []byte, error) {
	if !info.TLS {
		return "", nil, errors.New("unencrypted connection")
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.step++
	switch a.step {
	case 1:
		return []byte(a.user), nil
	case 2:
		return []byte(a.password), nil
	}
	return nil, errors.New("unexpected question")
}

// SendHook posts the message as JSON. "text" and "content" carry the same
// words for chat services that expect one of the two.
func (s Sender) SendHook(ctx context.Context, address string, msg Message) error {
	if _, err := CheckHook(address); err != nil {
		return err
	}
	text := msg.Subject + "\n" + msg.Text
	body, err := json.Marshal(map[string]any{"device": msg.Device, "at": msg.At.UTC().Format(time.RFC3339), "events": msg.Events, "text": text, "content": text})
	if err != nil {
		return FailedMalformed
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, bytes.NewReader(body))
	if err != nil {
		return FailedMalformed
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Ur-BackupOS")
	transport := &http.Transport{DialContext: s.dial, TLSClientConfig: s.tls(""), TLSHandshakeTimeout: 10 * time.Second, DisableKeepAlives: true, MaxResponseHeaderBytes: 16 << 10}
	client := http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return tlsFailure(err)
	}
	defer resp.Body.Close()
	_, _ = io.CopyN(io.Discard, resp.Body, 4<<10)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return FailedRejected
	}
	return nil
}
