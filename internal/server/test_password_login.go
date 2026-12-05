package server

import (
	"crypto/sha256"
	"crypto/subtle"
	"sync"
	"time"
)

// TestPasswordLogin is a TEST-ONLY console login for lab instances whose
// browser has no client certificate. It is off by default. When set, TLS
// accepts connections without a client certificate, but those connections can
// only reach the browser console routes; every API route still needs a
// verified certificate. A successful form login opens the same bounded,
// CSRF-protected session as the certificate login, bound to the configured
// client identity (ClientFingerprint must name an administrator client).
// Never enable it on a real appliance.
type TestPasswordLogin struct {
	Username          string `json:"username"`
	Password          string `json:"password"`
	ClientFingerprint string `json:"client_fingerprint_sha256"`
}

const (
	passwordFailuresMax = 5
	passwordLockout     = time.Minute
)

// passwordGate checks the lab credentials in constant time and locks all
// password attempts for a minute after five failures within that minute.
type passwordGate struct {
	user, pass [32]byte
	mu         sync.Mutex
	failures   int
	windowEnd  time.Time
	now        func() time.Time
}

func newPasswordGate(l *TestPasswordLogin) *passwordGate {
	return &passwordGate{user: sha256.Sum256([]byte(l.Username)), pass: sha256.Sum256([]byte(l.Password)), now: time.Now}
}

// check reports ok for matching credentials and locked when attempts are paused.
func (g *passwordGate) check(user, pass string) (ok, locked bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := g.now()
	if g.failures >= passwordFailuresMax && now.Before(g.windowEnd) {
		return false, true
	}
	if !now.Before(g.windowEnd) {
		g.failures = 0
	}
	u, p := sha256.Sum256([]byte(user)), sha256.Sum256([]byte(pass))
	match := subtle.ConstantTimeCompare(u[:], g.user[:]) & subtle.ConstantTimeCompare(p[:], g.pass[:])
	if match == 1 {
		g.failures = 0
		return true, false
	}
	if g.failures == 0 {
		g.windowEnd = now.Add(passwordLockout)
	}
	g.failures++
	return false, false
}
