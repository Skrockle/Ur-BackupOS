package access

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"
)

const sessionCookie = "__Host-urbackupos-session"
const maxSessions = 128
const maxSessionsPerCredential = 4

// accountCookie keeps the cookie of an account longer than any session: when
// it ends is up to the server, which forgets every session at a restart.
const accountCookie = 400 * 24 * time.Hour
const sessionLifetime = 30 * time.Minute
const sessionIdle = 5 * time.Minute

var errSession = errors.New("session or request protection invalid")

type browserSession struct {
	credential            string
	csrf                  [sha256.Size]byte
	issued, last, expires time.Time
	// account is a session of a console account: SetAccountIdle rules it.
	account bool
}

// Sessions is the bounded browser contract, not an independent authenticator.
// Callers MUST first recheck the current trusted identity, CA and revocation.
// credential is that verified certificate fingerprint, never request input.
// Browser routes reuse this contract after current certificate authorization.
type Sessions struct {
	mu           sync.Mutex
	origin, host string
	alias        func(host string) bool
	crossOrigin  *http.CrossOriginProtection
	sessions     map[[sha256.Size]byte]browserSession
	// labCredential is the TEST-ONLY certificate-less credential (see
	// EnableLabPassword); empty means every session needs a verified certificate.
	labCredential string
	// accounts lets sessions of console accounts (#105) bind to a connection
	// without a client certificate: the session cookie is then the bearer of
	// the console credential, which every request re-authenticates freshly.
	accounts bool
	// limited is set once SetAccountIdle rules the sessions of the accounts;
	// until then, and always for certificates, the fixed bounds hold.
	limited     bool
	accountIdle time.Duration
}

// SetAccountIdle ends the sessions of console accounts after this time without
// activity, also those that are open; zero never ends them by time.
func (s *Sessions) SetAccountIdle(idle time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limited, s.accountIdle = true, max(0, idle)
}

// Adopt takes over the live sessions of a console that ended in this same
// process, so that nobody has to sign in again. They stay in memory only, keep
// their clocks and bounds, and every request still re-authenticates its
// credential against the store. Another origin or another way to sign in
// starts without them.
func (s *Sessions) Adopt(ended *Sessions) {
	if ended == nil || ended == s {
		return
	}
	ended.mu.Lock()
	sessions := ended.sessions
	ended.sessions = make(map[[sha256.Size]byte]browserSession)
	origin, accounts, lab := ended.origin, ended.accounts, ended.labCredential
	ended.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if origin != s.origin || accounts != s.accounts || lab != s.labCredential || len(s.sessions) != 0 {
		return
	}
	now := time.Now()
	for id, v := range sessions {
		if !s.over(v, now) {
			s.sessions[id] = v
		}
	}
}

// EnableAccounts allows console account sessions on the separate web
// listener. The caller authenticates password and second factor itself and
// must recheck the credential against the store on every request.
func (s *Sessions) EnableAccounts() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.accounts = true
}

// SessionCredential returns the credential of the request's live session
// without touching its idle clock. Only a certificate-less connection on the
// configured host can use it; certificate sessions bind through the peer.
func (s *Sessions) SessionCredential(r *http.Request) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if !s.accounts || r.TLS == nil || len(r.TLS.PeerCertificates) != 0 || !s.serves(r.Host) {
		return "", false
	}
	id, ok := requestSession(r)
	if !ok {
		return "", false
	}
	v, ok := s.sessions[id]
	if !ok || s.over(v, now) {
		return "", false
	}
	return v.credential, true
}

// EnableLabPassword lets sessions for exactly this credential bind to a TLS
// connection without a client certificate. Only a lab test console may call it,
// and only after it verifies a password itself; sessions stay bounded and CSRF
// protected. Never enable it on a real appliance.
func (s *Sessions) EnableLabPassword(credential string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.labCredential = credential
}

func NewSessions(origin string) (*Sessions, error) {
	if len(origin) > 512 {
		return nil, errors.New("invalid browser origin")
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Opaque != "" || u.String() != origin {
		return nil, errors.New("invalid browser origin")
	}
	return &Sessions{origin: origin, host: u.Host, crossOrigin: http.NewCrossOriginProtection(), sessions: make(map[[sha256.Size]byte]browserSession)}, nil
}

func token() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
func validToken(value string) bool {
	if len(value) != 43 {
		return false
	}
	b, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(b) == 32 && base64.RawURLEncoding.EncodeToString(b) == value
}

func (s *Sessions) binding(r *http.Request, credential string, now time.Time) bool {
	if s.labCredential != "" && credential == s.labCredential && r.TLS != nil && len(r.TLS.PeerCertificates) == 0 && s.serves(r.Host) && !now.IsZero() {
		return true
	}
	if s.accounts && credential != "" && r.TLS != nil && len(r.TLS.PeerCertificates) == 0 && s.serves(r.Host) && !now.IsZero() {
		return true
	}
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 || !s.serves(r.Host) || now.IsZero() {
		return false
	}
	leaf := r.TLS.PeerCertificates[0]
	if leaf == nil || now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) {
		return false
	}
	sum := sha256.Sum256(leaf.Raw)
	return credential == hex.EncodeToString(sum[:])
}

// EnableAlias lets the console also answer to other names of this appliance,
// such as its name in the local network. alias gets the Host header, which an
// attacker may choose: it must accept nothing that anyone else can register.
func (s *Sessions) EnableAlias(alias func(host string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.alias = alias
}

// Serves reports whether a request for host is meant for this console.
func (s *Sessions) Serves(host string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.serves(host)
}

func (s *Sessions) serves(host string) bool {
	return host == s.host || s.alias != nil && s.alias(host)
}

// SameOrigin reports whether the request was sent by a page of this console
// under the very name it goes to.
func (s *Sessions) SameOrigin(r *http.Request) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sameOrigin(r)
}

func (s *Sessions) sameOrigin(r *http.Request) bool {
	want := s.origin
	if r.Host != s.host {
		if !s.serves(r.Host) {
			return false
		}
		want = "https://" + r.Host
	}
	origins := r.Header.Values("Origin")
	return len(origins) == 1 && origins[0] == want
}

func (s *Sessions) safeWrite(r *http.Request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions || r.URL.RawQuery != "" || r.URL.ForceQuery {
		return false
	}
	return s.sameOrigin(r) && len(r.Header.Values("Sec-Fetch-Site")) <= 1 && s.crossOrigin.Check(r) == nil
}

func (v browserSession) expired(now time.Time) bool {
	// Enforce elapsed-process AND wall-clock bounds: clock corrections cannot
	// extend a session, and a monotonic clock paused in suspend cannot hide idle.
	elapsed, idle := now.Sub(v.issued), now.Sub(v.last)
	wallElapsed, wallIdle := now.UTC().Sub(v.issued.UTC()), now.UTC().Sub(v.last.UTC())
	return elapsed < 0 || wallElapsed < 0 || elapsed >= sessionLifetime || wallElapsed >= sessionLifetime || idle >= sessionIdle || wallIdle >= sessionIdle || !now.Before(v.expires) || !now.UTC().Before(v.expires.UTC())
}

// over applies the bounds of the session's own kind.
func (s *Sessions) over(v browserSession, now time.Time) bool {
	if !v.account || !s.limited {
		return v.expired(now)
	}
	if now.Sub(v.issued) < 0 || now.UTC().Sub(v.issued.UTC()) < 0 {
		return true
	}
	return s.accountIdle > 0 && (now.Sub(v.last) >= s.accountIdle || now.UTC().Sub(v.last.UTC()) >= s.accountIdle)
}

// makeRoom ends the session of an account that rested longest, if there are
// too many: without a time limit forgotten browsers would lock their user out.
func (s *Sessions) makeRoom(credential string) {
	for {
		owned, all := 0, 0
		var own, any [sha256.Size]byte
		for id, v := range s.sessions {
			all++
			if v.account && (any == [sha256.Size]byte{} || v.last.Before(s.sessions[any].last)) {
				any = id
			}
			if v.credential != credential {
				continue
			}
			if owned++; own == [sha256.Size]byte{} || v.last.Before(s.sessions[own].last) {
				own = id
			}
		}
		switch {
		case owned >= maxSessionsPerCredential:
			delete(s.sessions, own)
		case all >= maxSessions && any != [sha256.Size]byte{}:
			delete(s.sessions, any)
		default:
			return
		}
	}
}

// Issue always uses the server process clock, preserving its monotonic reading.
func (s *Sessions) Issue(r *http.Request, credential string) (http.Cookie, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.issueLocked(r, credential, time.Now())
}

func (s *Sessions) issue(r *http.Request, credential string, now time.Time) (http.Cookie, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.issueLocked(r, credential, now)
}

func (s *Sessions) issueLocked(r *http.Request, credential string, now time.Time) (http.Cookie, string, error) {
	if r.Method != http.MethodPost || !s.binding(r, credential, now) || !s.safeWrite(r) {
		return http.Cookie{}, "", errSession
	}
	for id, v := range s.sessions {
		if s.over(v, now) {
			delete(s.sessions, id)
		}
	}
	account := s.accounts && s.limited && len(r.TLS.PeerCertificates) == 0
	if account {
		s.makeRoom(credential)
	}
	if len(s.sessions) >= maxSessions {
		return http.Cookie{}, "", errors.New("browser session capacity reached")
	}
	owned := 0
	for _, v := range s.sessions {
		if v.credential == credential {
			owned++
		}
	}
	if owned >= maxSessionsPerCredential {
		return http.Cookie{}, "", errors.New("identity session capacity reached")
	}
	raw, csrf := token(), token()
	expires := now.Add(sessionLifetime)
	if account {
		expires = now.Add(accountCookie)
	} else if len(r.TLS.PeerCertificates) == 0 {
		// Lab password session: bounded by the normal lifetime only.
	} else if end := r.TLS.PeerCertificates[0].NotAfter; end.Before(expires) {
		// Parsed certificate dates lack a monotonic reading. Preserve the
		// issuing process clock while retaining the same certificate deadline.
		expires = now.Add(end.Sub(now))
	}
	age := int(expires.Sub(now) / time.Second)
	if age < 1 {
		return http.Cookie{}, "", errSession
	}
	s.sessions[sha256.Sum256([]byte(raw))] = browserSession{credential: credential, csrf: sha256.Sum256([]byte(csrf)), issued: now, last: now, expires: expires, account: account}
	return http.Cookie{Name: sessionCookie, Value: raw, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, Expires: expires.UTC(), MaxAge: age}, csrf, nil
}

func requestSession(r *http.Request) ([sha256.Size]byte, bool) {
	value := ""
	count := 0
	for _, cookie := range r.Cookies() {
		if cookie.Name == sessionCookie {
			count++
			value = cookie.Value
		}
	}
	if count != 1 || !validToken(value) {
		return [sha256.Size]byte{}, false
	}
	return sha256.Sum256([]byte(value)), true
}

// Check never interprets role, source or repository request headers. A successful
// session check must still be followed by the shared Principal.Allows decision.
func (s *Sessions) Check(r *http.Request, credential string, write bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkLocked(r, credential, time.Now(), write)
}

func (s *Sessions) check(r *http.Request, credential string, now time.Time, write bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkLocked(r, credential, now, write)
}

// Peek is Check for a read that a page repeats by itself. It does not count as
// activity: an unattended page must not keep its session alive.
func (s *Sessions) Peek(r *http.Request, credential string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.examineLocked(r, credential, time.Now(), false, false)
}

func (s *Sessions) checkLocked(r *http.Request, credential string, now time.Time, write bool) error {
	return s.examineLocked(r, credential, now, write, true)
}

func (s *Sessions) examineLocked(r *http.Request, credential string, now time.Time, write, activity bool) error {
	if !s.binding(r, credential, now) {
		return errSession
	}
	if write && !s.safeWrite(r) {
		return errSession
	}
	if !write && r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
		return errSession
	}
	id, ok := requestSession(r)
	if !ok {
		return errSession
	}
	v, ok := s.sessions[id]
	if !ok || v.credential != credential {
		return errSession
	}
	if s.over(v, now) {
		delete(s.sessions, id)
		return errSession
	}
	if write {
		headers := r.Header.Values("X-CSRF-Token")
		if len(headers) != 1 || !validToken(headers[0]) {
			return errSession
		}
		actual := sha256.Sum256([]byte(headers[0]))
		if subtle.ConstantTimeCompare(actual[:], v.csrf[:]) != 1 {
			return errSession
		}
	}
	// Requests may capture time in a different order from lock acquisition.
	// Older in-flight requests must neither rewind activity nor log users out.
	if activity && now.After(v.last) {
		v.last = now
	}
	s.sessions[id] = v
	return nil
}

func (s *Sessions) End(r *http.Request, credential string) (http.Cookie, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.endLocked(r, credential, time.Now())
}

func (s *Sessions) end(r *http.Request, credential string, now time.Time) (http.Cookie, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.endLocked(r, credential, now)
}

func (s *Sessions) endLocked(r *http.Request, credential string, now time.Time) (http.Cookie, error) {
	if r.Method != http.MethodPost {
		return http.Cookie{}, errSession
	}
	if err := s.checkLocked(r, credential, now, true); err != nil {
		return http.Cookie{}, err
	}
	id, _ := requestSession(r)
	delete(s.sessions, id)
	return http.Cookie{Name: sessionCookie, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1, Expires: time.Unix(1, 0).UTC()}, nil
}
