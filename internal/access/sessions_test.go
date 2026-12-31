package access

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func sessionRequest(now time.Time, method string) (*http.Request, string) {
	r := httptest.NewRequest(method, "https://localhost:8443/api/test", nil)
	leaf := &x509.Certificate{Raw: []byte("synthetic-verified-certificate"), NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour)}
	r.TLS = &tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}, VerifiedChains: [][]*x509.Certificate{{leaf}}}
	r.Header.Set("Origin", "https://localhost:8443")
	r.Header.Set("Sec-Fetch-Site", "same-origin")
	sum := sha256.Sum256(leaf.Raw)
	return r, hex.EncodeToString(sum[:])
}

func TestBoundSessionAndCSRFAgainstDirectRequests(t *testing.T) {
	now := time.Now()
	s, err := NewSessions("https://localhost:8443")
	if err != nil {
		t.Fatal(err)
	}
	login, credential := sessionRequest(now, http.MethodPost)
	cookie, csrf, err := s.issue(login, credential, now)
	if err != nil {
		t.Fatal(err)
	}
	if cookie.Name != "__Host-urbackupos-session" || !cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" || cookie.Domain != "" {
		t.Fatal("unsafe session cookie")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*http.Request)
		want   bool
	}{
		{"valid", func(*http.Request) {}, true},
		{"no-csrf", func(r *http.Request) { r.Header.Del("X-CSRF-Token") }, false},
		{"wrong-csrf", func(r *http.Request) { r.Header.Set("X-CSRF-Token", strings.Repeat("A", 43)) }, false},
		{"duplicate-csrf", func(r *http.Request) { r.Header.Add("X-CSRF-Token", csrf) }, false},
		{"cross-origin", func(r *http.Request) { r.Header.Set("Origin", "https://evil.invalid") }, false},
		{"missing-origin", func(r *http.Request) { r.Header.Del("Origin") }, false},
		{"null-origin", func(r *http.Request) { r.Header.Set("Origin", "null") }, false},
		{"duplicate-origin", func(r *http.Request) { r.Header.Add("Origin", "https://localhost:8443") }, false},
		{"same-site", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }, false},
		{"wrong-host", func(r *http.Request) { r.Host = "evil.invalid" }, false},
		{"no-tls", func(r *http.Request) { r.TLS = nil }, false},
		{"unverified", func(r *http.Request) { r.TLS.VerifiedChains = nil }, false},
		{"other-certificate", func(r *http.Request) {
			copy := *r.TLS.PeerCertificates[0]
			copy.Raw = []byte("other")
			r.TLS.PeerCertificates = []*x509.Certificate{&copy}
		}, false},
		{"duplicate-cookie", func(r *http.Request) { r.AddCookie(&cookie) }, false},
		{"query-token", func(r *http.Request) { r.URL.RawQuery = "csrf=" + csrf }, false},
		{"mutating-get", func(r *http.Request) { r.Method = http.MethodGet }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := sessionRequest(now, http.MethodPost)
			r.AddCookie(&cookie)
			r.Header.Set("X-CSRF-Token", csrf)
			tc.mutate(r)
			if got := s.check(r, credential, now, true) == nil; got != tc.want {
				t.Fatal("unexpected session decision", got)
			}
		})
	}
	read, _ := sessionRequest(now, http.MethodGet)
	read.Header.Del("Origin")
	read.AddCookie(&cookie)
	if err = s.check(read, credential, now, false); err != nil {
		t.Fatal("read failed", err)
	}
	if err = s.check(read, strings.Repeat("0", 64), now, false); err == nil {
		t.Fatal("foreign credential used session")
	}
	logout, _ := sessionRequest(now, http.MethodPost)
	logout.AddCookie(&cookie)
	logout.Header.Set("X-CSRF-Token", csrf)
	expired, err := s.end(logout, credential, now)
	if err != nil || expired.MaxAge >= 0 {
		t.Fatal("logout failed")
	}
	if err = s.check(read, credential, now, false); err == nil {
		t.Fatal("logged-out session remained valid")
	}
}

func TestSessionExpiryCapacityAndLoginOrigin(t *testing.T) {
	now := time.Now()
	s, err := NewSessions("https://localhost:8443")
	if err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 128; n++ {
		r, credential := sessionRequest(now, http.MethodPost)
		r.TLS.PeerCertificates[0].Raw = []byte(fmt.Sprint("synthetic-credential-", n))
		sum := sha256.Sum256(r.TLS.PeerCertificates[0].Raw)
		credential = hex.EncodeToString(sum[:])
		if _, _, err = s.issue(r, credential, now); err != nil {
			t.Fatal(err)
		}
	}
	r, credential := sessionRequest(now, http.MethodPost)
	if _, _, err = s.issue(r, credential, now); err == nil {
		t.Fatal("unbounded sessions")
	}
	cookie, _, err := s.issue(r, credential, now.Add(6*time.Minute))
	if err != nil {
		t.Fatal("expired sessions not reclaimed", err)
	}
	read, _ := sessionRequest(now, http.MethodGet)
	read.AddCookie(&cookie)
	if err = s.check(read, credential, now.Add(5*time.Minute), false); err == nil {
		t.Fatal("clock rollback accepted")
	}
	cookie, _, err = s.issue(r, credential, now.Add(7*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	read.Header.Del("Cookie")
	read.AddCookie(&cookie)
	if err = s.check(read, credential, now.Add(13*time.Minute), false); err == nil {
		t.Fatal("idle deadline not enforced")
	}
	cookie, _, err = s.issue(r, credential, now.Add(14*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	read.Header.Del("Cookie")
	read.AddCookie(&cookie)
	for minute := 15; minute < 44; minute++ {
		if err = s.check(read, credential, now.Add(time.Duration(minute)*time.Minute), false); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.check(read, credential, now.Add(44*time.Minute), false); err == nil {
		t.Fatal("activity extended absolute deadline")
	}
	r.Header.Set("Origin", "https://evil.invalid")
	if _, _, err = s.issue(r, credential, now); err == nil {
		t.Fatal("cross-origin login accepted")
	}
	for _, origin := range []string{"http://localhost:8443", "https://localhost:8443/path", "https://user:pass@localhost:8443", "https://localhost:8443?token=secret", "null"} {
		if _, err = NewSessions(origin); err == nil {
			t.Fatal("invalid origin accepted")
		}
	}
}

func TestSessionPerCredentialQuotaAndAmbiguousFetchMetadata(t *testing.T) {
	now := time.Now()
	s, err := NewSessions("https://localhost:8443")
	if err != nil {
		t.Fatal(err)
	}
	r, credential := sessionRequest(now, http.MethodPost)
	for n := 0; n < 4; n++ {
		if _, _, err = s.issue(r, credential, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err = s.issue(r, credential, now); err == nil {
		t.Fatal("one credential exhausted global session budget")
	}
	other, otherCredential := sessionRequest(now, http.MethodPost)
	other.TLS.PeerCertificates[0].Raw = []byte("another-verified-credential")
	sum := sha256.Sum256(other.TLS.PeerCertificates[0].Raw)
	otherCredential = hex.EncodeToString(sum[:])
	other.Header.Add("Sec-Fetch-Site", "cross-site")
	if _, _, err = s.issue(other, otherCredential, now); err == nil {
		t.Fatal("ambiguous fetch metadata accepted")
	}
}

func TestConcurrentSessionCreationCannotExceedIdentityQuota(t *testing.T) {
	now := time.Now()
	s, err := NewSessions("https://localhost:8443")
	if err != nil {
		t.Fatal(err)
	}
	var workers sync.WaitGroup
	var granted atomic.Int32
	for n := 0; n < 32; n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			r, credential := sessionRequest(now, http.MethodPost)
			cookie, csrf, err := s.issue(r, credential, now)
			if err != nil {
				return
			}
			granted.Add(1)
			r.AddCookie(&cookie)
			r.Header.Set("X-CSRF-Token", csrf)
			if err = s.check(r, credential, now, true); err != nil {
				t.Error("new session failed protection check")
			}
		}()
	}
	workers.Wait()
	if granted.Load() != 4 {
		t.Fatal("concurrent quota failed", granted.Load())
	}
}

func TestAbsoluteSessionLimitIndependentOfCertificateWallDeadline(t *testing.T) {
	now := time.Now()
	// Certificate dates have no monotonic component. An absolute session cap
	// must additionally use its own issued time, not only that wall deadline.
	v := browserSession{issued: now, last: now.Add(31 * time.Minute), expires: now.Add(time.Hour).Round(0)}
	if !v.expired(now.Add(31 * time.Minute)) {
		t.Fatal("certificate deadline extended the absolute session lifetime")
	}
}

func TestReorderedConcurrentRequestsCannotRewindOrInvalidateIdleClock(t *testing.T) {
	now := time.Now()
	s, err := NewSessions("https://localhost:8443")
	if err != nil {
		t.Fatal(err)
	}
	r, credential := sessionRequest(now, http.MethodPost)
	cookie, _, err := s.issue(r, credential, now)
	if err != nil {
		t.Fatal(err)
	}
	read, _ := sessionRequest(now, http.MethodGet)
	read.AddCookie(&cookie)
	if err = s.check(read, credential, now.Add(time.Second), false); err != nil {
		t.Fatal(err)
	}
	// Captured earlier, but scheduled after the other request acquired the lock.
	if err = s.check(read, credential, now.Add(500*time.Millisecond), false); err != nil {
		t.Fatal("reordered request invalidated valid session")
	}
	if err = s.check(read, credential, now.Add(5*time.Minute+500*time.Millisecond), false); err != nil {
		t.Fatal("last activity was moved backwards")
	}
}

func TestPublicSessionBoundaryUsesServerClockUnderConcurrentRequests(t *testing.T) {
	r, credential := sessionRequest(time.Now(), http.MethodPost)
	s, err := NewSessions("https://localhost:8443")
	if err != nil {
		t.Fatal(err)
	}
	cookie, csrf, err := s.Issue(r, credential)
	if err != nil {
		t.Fatal(err)
	}
	r.AddCookie(&cookie)
	r.Header.Set("X-CSRF-Token", csrf)
	var workers sync.WaitGroup
	for n := 0; n < 32; n++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if err := s.Check(r, credential, true); err != nil {
				t.Error("concurrent session request rejected")
			}
		}()
	}
	workers.Wait()
	if _, err = s.End(r, credential); err != nil {
		t.Fatal(err)
	}
	if err = s.Check(r, credential, true); err == nil {
		t.Fatal("ended public session accepted")
	}
}

func TestPublicLoginCapturesClockAfterAcquiringSessionLock(t *testing.T) {
	now := time.Now()
	r, credential := sessionRequest(now, http.MethodPost)
	s, err := NewSessions("https://localhost:8443")
	if err != nil {
		t.Fatal(err)
	}
	type result struct {
		cookie http.Cookie
		err    error
	}
	done := make(chan result, 1)
	started := make(chan struct{})
	s.mu.Lock()
	go func() { close(started); cookie, _, err := s.Issue(r, credential); done <- result{cookie, err} }()
	<-started
	time.Sleep(20 * time.Millisecond) // The sole runnable caller waits on our lock.
	released := time.Now()
	s.mu.Unlock()
	issued := <-done
	if issued.err != nil {
		t.Fatal(issued.err)
	}
	s.mu.Lock()
	record := s.sessions[sha256.Sum256([]byte(issued.cookie.Value))]
	s.mu.Unlock()
	if record.issued.Before(released) {
		t.Fatal("login used a timestamp captured before serialization")
	}
}

// A page that asks by itself must not keep its session alive.
func TestPeekIsNoActivity(t *testing.T) {
	now := time.Now()
	s, err := NewSessions("https://localhost:8443")
	if err != nil {
		t.Fatal(err)
	}
	r, credential := sessionRequest(now, http.MethodPost)
	cookie, _, err := s.issue(r, credential, now)
	if err != nil {
		t.Fatal(err)
	}
	read, _ := sessionRequest(now, http.MethodGet)
	read.AddCookie(&cookie)
	peek := func(at time.Time) error { return s.examineLocked(read, credential, at, false, false) }
	for at := time.Duration(0); at < sessionIdle; at += 30 * time.Second {
		if err := peek(now.Add(at)); err != nil {
			t.Fatal(at, err)
		}
	}
	if peek(now.Add(sessionIdle)) == nil {
		t.Fatal("peeks kept the session alive")
	}
	if s.Peek(r, credential) == nil {
		t.Fatal("peek accepts a write")
	}
}

func TestAccountSessionsFollowTheirOwnLimit(t *testing.T) {
	now := time.Now()
	s, err := NewSessions("https://localhost:8443")
	if err != nil {
		t.Fatal(err)
	}
	s.EnableAccounts()
	s.SetAccountIdle(30 * time.Minute)
	open := func(at time.Time) http.Cookie {
		t.Helper()
		r, _ := sessionRequest(at, http.MethodPost)
		r.TLS.PeerCertificates, r.TLS.VerifiedChains = nil, nil
		cookie, _, err := s.issue(r, "account", at)
		if err != nil {
			t.Fatal(err)
		}
		return cookie
	}
	check := func(c http.Cookie, at time.Time, activity bool) error {
		r, _ := sessionRequest(at, http.MethodGet)
		r.TLS.PeerCertificates, r.TLS.VerifiedChains = nil, nil
		r.AddCookie(&c)
		return s.examineLocked(r, "account", at, false, activity)
	}
	c := open(now)
	at := now
	for range 20 { // far beyond the bound of a certificate session
		if at = at.Add(29 * time.Minute); check(c, at, true) != nil {
			t.Fatal("active session ended", at.Sub(now))
		}
	}
	if check(c, at.Add(29*time.Minute), false) != nil || check(c, at.Add(30*time.Minute), true) == nil {
		t.Fatal("idle bound")
	}
	// Off: only the server ends it.
	c = open(now)
	s.SetAccountIdle(0)
	if check(c, now.Add(90*24*time.Hour), true) != nil {
		t.Fatal("ended without a limit")
	}
	s.SetAccountIdle(5 * time.Minute)
	if check(c, now.Add(90*24*time.Hour+6*time.Minute), true) == nil {
		t.Fatal("new limit does not reach an open session")
	}
	// Forgotten browsers never lock their user out: the one that rested
	// longest makes room.
	s.SetAccountIdle(0)
	var all []http.Cookie
	for i := range maxSessionsPerCredential + 1 {
		all = append(all, open(now.Add(time.Duration(i)*time.Second)))
	}
	if check(all[0], now.Add(time.Minute), true) == nil || check(all[1], now.Add(time.Minute), true) != nil || check(all[len(all)-1], now.Add(time.Minute), true) != nil {
		t.Fatal("wrong session made room")
	}
	// A certificate keeps its fixed bounds.
	r, credential := sessionRequest(now, http.MethodPost)
	cert, _, err := s.issue(r, credential, now)
	if err != nil {
		t.Fatal(err)
	}
	r, _ = sessionRequest(now, http.MethodGet)
	r.AddCookie(&cert)
	if s.check(r, credential, now.Add(sessionIdle), false) == nil {
		t.Fatal("certificate session without its idle bound")
	}
}

// A console that starts again in the same process keeps its users, with the
// clocks they had. Another origin or way to sign in does not inherit them.
func TestSessionsSurviveARestartInTheSameProcess(t *testing.T) {
	now := time.Now()
	console := func(origin string, accounts bool) *Sessions {
		t.Helper()
		s, err := NewSessions(origin)
		if err != nil {
			t.Fatal(err)
		}
		if accounts {
			s.EnableAccounts()
		}
		s.SetAccountIdle(30 * time.Minute)
		return s
	}
	const origin = "https://localhost:8443"
	ended := console(origin, true)
	open := func(at time.Time) http.Cookie {
		t.Helper()
		r, _ := sessionRequest(at, http.MethodPost)
		r.TLS.PeerCertificates, r.TLS.VerifiedChains = nil, nil
		cookie, _, err := ended.issue(r, "account", at)
		if err != nil {
			t.Fatal(err)
		}
		return cookie
	}
	check := func(s *Sessions, c http.Cookie, at time.Time) error {
		r, _ := sessionRequest(at, http.MethodGet)
		r.TLS.PeerCertificates, r.TLS.VerifiedChains = nil, nil
		r.AddCookie(&c)
		return s.examineLocked(r, "account", at, false, false)
	}
	idle, live := open(now.Add(-31*time.Minute)), open(now.Add(-20*time.Minute))
	next := console(origin, true)
	next.Adopt(ended)
	if check(next, live, now) != nil {
		t.Fatal("signed out by the restart")
	}
	if check(next, idle, now) == nil || check(next, live, now.Add(11*time.Minute)) == nil {
		t.Fatal("the restart prolonged a session")
	}
	if len(ended.sessions) != 0 {
		t.Fatal("the ended console still knows them")
	}
	for _, other := range []*Sessions{console("https://localhost:9443", true), console(origin, false)} {
		ended = console(origin, true)
		c := open(now)
		other.Adopt(ended)
		if len(other.sessions) != 0 || check(other, c, now) == nil {
			t.Fatal("foreign console took the sessions over")
		}
	}
	next.Adopt(nil)
	next.Adopt(next)
}
