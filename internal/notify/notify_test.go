package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/notify/notifytest"
)

var sample = Message{Subject: "backup-01: Backup fehlgeschlagen für Büro\r\nBcc: x@example.com", Text: "Zeile eins\nZeile zwei: ü", Device: "backup-01", At: time.Unix(1_800_000_000, 0), Events: []Event{{Kind: "backup-failed", Title: "db-01"}}}

func send(t *testing.T, s *notifytest.SMTP, change func(*Mail), password string) error {
	t.Helper()
	m := Mail{Host: "127.0.0.1", Port: s.Port, Security: StartTLS, User: s.User, From: "a@example.com", To: []string{"b@example.com", "c@example.com"}}
	if change != nil {
		change(&m)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return Sender{Roots: s.Roots, Loopback: true}.SendMail(ctx, m, password, sample)
}

func TestMailIsDeliveredEncryptedAndSignedIn(t *testing.T) {
	for name, c := range map[string]struct {
		server *notifytest.SMTP
		change func(*Mail)
	}{
		"starttls plain": {&notifytest.SMTP{Auth: "PLAIN LOGIN", User: "u", Pass: "geheim"}, nil},
		"starttls login": {&notifytest.SMTP{Auth: "LOGIN", User: "u", Pass: "geheim"}, nil},
		"tls":            {&notifytest.SMTP{Implicit: true, Auth: "PLAIN", User: "u", Pass: "geheim"}, func(m *Mail) { m.Security = TLS }},
		"relay":          {&notifytest.SMTP{NoStartTLS: true}, func(m *Mail) { m.Security = Plain }},
	} {
		s := c.server.Start(t)
		if err := send(t, s, c.change, s.Pass); err != nil {
			t.Fatal(name, err)
		}
		got := s.Messages()
		if len(got) != 1 {
			t.Fatal(name, "messages", len(got))
		}
		head, _, _ := strings.Cut(got[0], "\n\n")
		if notifytest.Body(got[0]) != sample.Text || strings.Contains(head, "\nBcc:") || !strings.Contains(head, "To: b@example.com, c@example.com") || !strings.Contains(head, "Subject: =?utf-8?q?") {
			t.Fatalf("%s: %q", name, got[0])
		}
		if plain := s.Unencrypted(); strings.Contains(plain, "AUTH") || name != "relay" && strings.Contains(plain, "MAIL") {
			t.Fatal(name, "sent without encryption", plain)
		}
	}
}

func TestMailFailuresAreNamedAndSayNothingElse(t *testing.T) {
	for name, c := range map[string]struct {
		server   *notifytest.SMTP
		change   func(*Mail)
		password string
		want     Failure
	}{
		"password":     {&notifytest.SMTP{Auth: "PLAIN", User: "u", Pass: "geheim"}, nil, "falsch", FailedLogin},
		"no starttls":  {&notifytest.SMTP{NoStartTLS: true, Auth: "PLAIN", User: "u", Pass: "geheim"}, nil, "geheim", FailedTLS},
		"no sign-in":   {&notifytest.SMTP{User: "u"}, nil, "x", FailedLogin},
		"recipient":    {&notifytest.SMTP{RefuseTo: "c@"}, nil, "", FailedAddress},
		"closed port":  {&notifytest.SMTP{}, func(m *Mail) { m.Port = 1 }, "", FailedConnect},
		"tls expected": {&notifytest.SMTP{}, func(m *Mail) { m.Security = TLS }, "", FailedTLS},
	} {
		s := c.server.Start(t)
		err := send(t, s, c.change, c.password)
		if err != c.want || strings.Contains(err.Error(), "geheim") || len(s.Messages()) != 0 {
			t.Fatal(name, err, len(s.Messages()))
		}
		if strings.Contains(s.Unencrypted(), "AUTH") {
			t.Fatal(name, "password sent without encryption")
		}
	}
	s := (&notifytest.SMTP{}).Start(t)
	m := Mail{Host: "127.0.0.1", Port: s.Port, Security: StartTLS, From: "a@example.com", To: []string{"b@example.com"}}
	if err := (Sender{Loopback: true}).SendMail(context.Background(), m, "", sample); err != FailedTLS {
		t.Fatal("untrusted certificate accepted", err)
	}
	if err := (Sender{Roots: s.Roots}).SendMail(context.Background(), m, "", sample); err != FailedConnect {
		t.Fatal("reached the appliance itself", err)
	}
}

func TestSettingsAreChecked(t *testing.T) {
	good := Mail{Host: "mail.example.com", Port: 587, Security: StartTLS, User: "u", From: "a@example.com", To: []string{"b@example.com"}}
	if good.Check() != nil {
		t.Fatal("refused")
	}
	for name, change := range map[string]func(*Mail){
		"host":               func(m *Mail) { m.Host = "mail example" },
		"host with port":     func(m *Mail) { m.Host = "mail:25" },
		"port":               func(m *Mail) { m.Port = 0 },
		"security":           func(m *Mail) { m.Security = "" },
		"password in clear":  func(m *Mail) { m.Security = Plain },
		"user":               func(m *Mail) { m.User = "u\r\nx" },
		"from":               func(m *Mail) { m.From = "a@example.com>\r\nRCPT TO:<x@example.com" },
		"name":               func(m *Mail) { m.From = "A <a@example.com>" },
		"nobody":             func(m *Mail) { m.To = nil },
		"twice":              func(m *Mail) { m.To = []string{"b@example.com", "b@example.com"} },
		"two in one address": func(m *Mail) { m.To = []string{"b@example.com,c@example.com"} },
	} {
		m := good
		change(&m)
		if m.Check() == nil {
			t.Error("accepted", name)
		}
	}
	for _, bad := range []string{"", "http://example.com/x", "https://", "https://u:p@example.com/", "https://example.com/#x", "https://exa mple.com/", "https://example.com:0/", "file:///etc/passwd", "https://example.com/" + strings.Repeat("a", 3000)} {
		if _, err := CheckHook(bad); err == nil {
			t.Error("accepted", bad)
		}
	}
	if host, err := CheckHook("https://chat.example.com:8443/hooks/secret?x=1"); err != nil || host != "chat.example.com:8443" {
		t.Fatal(host, err)
	}
}

func TestHookPostsOnceWithoutFollowing(t *testing.T) {
	var bodies []string
	status := http.StatusOK
	var server *httptest.Server
	server = httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		bodies = append(bodies, r.Method+" "+r.URL.Path+" "+string(b))
		if status == http.StatusFound {
			w.Header().Set("Location", server.URL+"/else")
		}
		w.WriteHeader(status)
	}))
	cert, roots := notifytest.Certificate(t)
	server.TLS = notifytest.Config(cert)
	server.StartTLS()
	defer server.Close()
	s := Sender{Roots: roots, Loopback: true}
	if err := s.SendHook(context.Background(), server.URL+"/hook", sample); err != nil {
		t.Fatal(err)
	}
	var got struct {
		Device, Text, Content, At string
		Events                    []Event
	}
	raw, ok := strings.CutPrefix(bodies[0], "POST /hook ")
	if !ok || json.Unmarshal([]byte(raw), &got) != nil || got.Device != "backup-01" || got.Text != got.Content || !strings.Contains(got.Text, sample.Text) || len(got.Events) != 1 {
		t.Fatal(bodies)
	}
	for _, status = range []int{http.StatusFound, http.StatusForbidden} {
		bodies = nil
		if err := s.SendHook(context.Background(), server.URL+"/hook", sample); err != FailedRejected || len(bodies) != 1 {
			t.Fatal(status, err, bodies)
		}
	}
	if err := (Sender{Loopback: true}).SendHook(context.Background(), server.URL, sample); err != FailedTLS {
		t.Fatal("untrusted certificate accepted", err)
	}
	if err := (Sender{Roots: roots}).SendHook(context.Background(), server.URL, sample); err != FailedConnect {
		t.Fatal("reached the appliance itself", err)
	}
}
