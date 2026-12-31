package state

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/argon2"

	"ur-backupos/internal/access"
)

// Console accounts (#105, stage 2) let people sign in to the browser console
// with a password and a second factor instead of a browser client
// certificate. An account is an ordinary managed identity: its role and
// scopes live in identities, and its credential is a row in
// identity_credentials whose fingerprint is a random console credential, not a
// certificate hash. Every request therefore keeps the fresh identity check
// (revocation, expiry) the certificate path uses; no TLS peer can present it.

var ErrConsoleLogin = errors.New("console login rejected")

// ErrConsoleCodeNeeded: the password is right, the second factor is missing.
var ErrConsoleCodeNeeded = errors.New("console login needs the second factor")

// ErrConsoleCode: the code does not belong to the new second factor.
var ErrConsoleCode = errors.New("console code rejected")

// ErrConsolePassword rejects a new password: too short or too long, blank, or
// equal to the password it replaces.
var ErrConsolePassword = errors.New("console password rejected")

const (
	consoleFailuresMax = 5
	consoleLockout     = 5 * time.Minute
	// Credentials of every kind are bounded to 24 hours; each successful
	// sign-in renews the console credential's window.
	consoleCredential = 24 * time.Hour
	argonTime         = 3
	argonMemory       = 64 * 1024
	argonThreads      = 2
	argonKeyLen       = 32
	totpIssuer        = "Ur-BackupOS"
)

var consoleAccountTable = `CREATE TABLE console_accounts (
 identity_id TEXT PRIMARY KEY NOT NULL REFERENCES identities(id) ON DELETE RESTRICT,
 credential TEXT NOT NULL UNIQUE REFERENCES identity_credentials(fingerprint) ON DELETE RESTRICT,
 password_hash TEXT NOT NULL CHECK(length(password_hash) BETWEEN 60 AND 200),
 totp_secret TEXT NOT NULL DEFAULT '' CHECK(length(totp_secret) <= 64 AND totp_secret NOT GLOB '*[^A-Z2-7]*'),
 totp_confirmed INTEGER NOT NULL DEFAULT 0 CHECK(totp_confirmed IN (0,1)),
 totp_last_step INTEGER NOT NULL DEFAULT 0 CHECK(totp_last_step >= 0),
 failures INTEGER NOT NULL DEFAULT 0 CHECK(failures >= 0),
 locked_until INTEGER NOT NULL DEFAULT 0 CHECK(locked_until >= 0),
 created INTEGER NOT NULL CHECK(created > 0)
) STRICT`

func validPassword(p string) bool {
	return len(p) >= 12 && len(p) <= 256 && strings.TrimSpace(p) != ""
}

func hashPassword(password string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	enc := base64.RawStdEncoding
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s", argon2.Version, argonMemory, argonTime, argonThreads, enc.EncodeToString(salt), enc.EncodeToString(key)), nil
}

// checkPassword accepts only the exact parameters this version writes.
func checkPassword(encoded, password string) bool {
	parts := strings.Split(encoded, "$")
	if len(parts) != 6 || parts[1] != "argon2id" || parts[2] != fmt.Sprintf("v=%d", argon2.Version) || parts[3] != fmt.Sprintf("m=%d,t=%d,p=%d", argonMemory, argonTime, argonThreads) {
		return false
	}
	enc := base64.RawStdEncoding
	salt, err := enc.DecodeString(parts[4])
	if err != nil || len(salt) != 16 {
		return false
	}
	want, err := enc.DecodeString(parts[5])
	if err != nil || len(want) != argonKeyLen {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummyHash keeps the cost of an unknown account equal to a known one.
var dummyHash, _ = hashPassword("ur-backupos-unknown-account")

func newConsoleCredential(id string) string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	sum := sha256.Sum256(append([]byte("ubos-console-credential-v1\x00"+id+"\x00"), b...))
	return hex.EncodeToString(sum[:])
}

// CreateConsoleAccount is a trusted LOCAL operation (CLI with the exclusive
// state lock, so the server is stopped): it creates an active identity with its role and scopes and a console
// credential. The first sign-in replaces the password.
func (s *Store) CreateConsoleAccount(ctx context.Context, p access.Principal, password string, now time.Time) error {
	if s.schema < 21 || !validTime(now) || p.Validate() != nil || p.ID == "local-admin" || !validPassword(password) {
		return errIdentity
	}
	if p.Role != access.Administrator && p.Role != access.BackupOperator && p.Role != access.Auditor {
		return errIdentity
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var exists int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM identities WHERE id=?", p.ID).Scan(&exists); err != nil || exists != 0 {
			return errIdentity
		}
		return insertConsoleAccount(ctx, tx, "local-admin", p, hash, now)
	})
}

// insertConsoleAccount writes a checked principal that does not exist yet. Its
// password counts as one that somebody else knows.
func insertConsoleAccount(ctx context.Context, tx *sql.Tx, actor string, p access.Principal, hash string, now time.Time) error {
	for _, table := range [][2]any{{"identities", maxIdentities}, {"identity_credentials", maxIdentityCredentials}} {
		if err := identityCapacity(ctx, tx, table[0].(string), table[1].(int)); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO identities(id,role,state) VALUES(?,?,'active')", p.ID, string(p.Role)); err != nil {
		return errIdentity
	}
	for _, id := range p.SourceIDs {
		if _, err := tx.ExecContext(ctx, "INSERT INTO identity_sources VALUES(?,?)", p.ID, id); err != nil {
			return errIdentity
		}
	}
	for _, id := range p.RepositoryIDs {
		if _, err := tx.ExecContext(ctx, "INSERT INTO identity_repositories VALUES(?,?)", p.ID, id); err != nil {
			return errIdentity
		}
	}
	credential := newConsoleCredential(p.ID)
	if _, err := tx.ExecContext(ctx, "INSERT INTO identity_credentials(fingerprint,identity_id,not_before,not_after) VALUES(?,?,?,?)", credential, p.ID, now.Unix(), now.Add(consoleCredential).Unix()); err != nil {
		return errIdentity
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO console_accounts(identity_id,credential,password_hash,created) VALUES(?,?,?,?)", p.ID, credential, hash, now.Unix()); err != nil {
		return errIdentity
	}
	if _, err := tx.ExecContext(ctx, "INSERT INTO console_onetime VALUES(?)", p.ID); err != nil {
		return errIdentity
	}
	return addIdentityEvent(ctx, tx, actor, p.ID, "identity.enrolled", now, false)
}

// ResetConsoleAccount is the trusted LOCAL recovery: new password, second
// factor cleared, lockout lifted. The next sign-in replaces the password.
func (s *Store) ResetConsoleAccount(ctx context.Context, id, password string, now time.Time) error {
	if s.schema < 21 || !validTime(now) || !validID(id) || !validPassword(password) {
		return errIdentity
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "UPDATE console_accounts SET password_hash=?,totp_secret='',totp_confirmed=0,totp_last_step=0,failures=0,locked_until=0 WHERE identity_id=?", hash, id)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return errIdentity
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO console_onetime VALUES(?)", id); err != nil {
			return err
		}
		if err := dropRecovery(ctx, tx, id); err != nil {
			return err
		}
		return addIdentityEvent(ctx, tx, "local-admin", id, "credential.rotated", now, false)
	})
}

// ConsoleSession is the result of a password check: the fresh principal and
// the console credential that every later request re-authenticates.
type ConsoleSession struct {
	Principal  access.Principal
	Credential string
	Onetime    bool // somebody else set the password: only replacing it is allowed
}

func totpStep(now time.Time) uint64 { return uint64(now.Unix()) / 30 }

// matchTOTP returns the accepted step (current ±1) for a 6-digit code.
func matchTOTP(secret, code string, now time.Time) (uint64, bool) {
	if len(code) != 6 {
		return 0, false
	}
	for _, skew := range []int64{0, -30, 30} {
		at := now.Add(time.Duration(skew) * time.Second)
		ok, err := totp.ValidateCustom(code, secret, at, totp.ValidateOpts{Period: 30, Skew: 0, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if err == nil && ok {
			return totpStep(at), true
		}
	}
	return 0, false
}

// ConsoleLogin checks password and, once enrolled, the second factor. Failed
// attempts count per account and lock it for five minutes after five
// failures; a used code step is never accepted again. Unknown accounts cost
// the same password work and reveal nothing.
//
// Without a code an account that has a second factor gets
// ErrConsoleCodeNeeded and only the Credential to continue with
// ConsoleLoginCode: nothing is open yet, and the failures stay counted.
func (s *Store) ConsoleLogin(ctx context.Context, id, password, code string, now time.Time) (ConsoleSession, error) {
	return s.consoleLogin(ctx, id, password, "", code, now)
}

// ConsoleLoginCode is the second step of ConsoleLogin. credential comes from
// the first one; it is void once the password or the rights have changed.
func (s *Store) ConsoleLoginCode(ctx context.Context, id, credential, code string, now time.Time) (ConsoleSession, error) {
	if !validFingerprint(credential) || code == "" {
		return ConsoleSession{}, ErrConsoleLogin
	}
	return s.consoleLogin(ctx, id, "", credential, code, now)
}

// KeepConsoleCredential lets the credential of an open session go on: how long
// a session may last is decided where it is kept. A revoked or replaced
// credential stays void.
func (s *Store) KeepConsoleCredential(ctx context.Context, credential string, now time.Time) error {
	if s.schema < 21 || !validFingerprint(credential) || !validTime(now) {
		return errIdentity
	}
	var end int64
	if s.db.QueryRowContext(ctx, "SELECT not_after FROM identity_credentials WHERE fingerprint=? AND revoked_at=0", credential).Scan(&end) != nil {
		return errIdentity
	}
	if end > now.Add(consoleCredential/2).Unix() {
		return nil
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, "UPDATE identity_credentials SET not_after=? WHERE fingerprint=? AND revoked_at=0 AND fingerprint IN (SELECT credential FROM console_accounts)", now.Add(consoleCredential).Unix(), credential)
		return err
	})
}

func (s *Store) consoleLogin(ctx context.Context, id, password, known, code string, now time.Time) (ConsoleSession, error) {
	if s.schema < 21 || !validTime(now) || len(password) > 256 {
		return ConsoleSession{}, ErrConsoleLogin
	}
	type row struct {
		credential, hash, secret string
		confirmed                int
		lastStep, failures       int64
		locked                   int64
	}
	var r row
	found := validID(id) && s.db.QueryRowContext(ctx, "SELECT credential,password_hash,totp_secret,totp_confirmed,totp_last_step,failures,locked_until FROM console_accounts WHERE identity_id=?", id).Scan(&r.credential, &r.hash, &r.secret, &r.confirmed, &r.lastStep, &r.failures, &r.locked) == nil
	hash := dummyHash
	if found {
		hash = r.hash
	}
	passwordOK := known == "" && checkPassword(hash, password)
	var session ConsoleSession
	// A rejection commits its counters and denial note, then reports failure:
	// returning an error from the transaction would roll them back.
	rejected, needed := false, false
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rejected, needed = false, false
		if !found {
			rejected = true
			return identityDenial(ctx, tx, now)
		}
		// Re-read inside the transaction: a concurrent attempt may have
		// locked the account or used the code step meanwhile.
		if err := tx.QueryRowContext(ctx, "SELECT credential,password_hash,totp_secret,totp_confirmed,totp_last_step,failures,locked_until FROM console_accounts WHERE identity_id=?", id).Scan(&r.credential, &r.hash, &r.secret, &r.confirmed, &r.lastStep, &r.failures, &r.locked); err != nil || r.hash != hash {
			return ErrConsoleLogin
		}
		fail := func() error {
			failures := r.failures + 1
			locked := int64(0)
			if failures >= consoleFailuresMax {
				failures, locked = 0, now.Add(consoleLockout).Unix()
			}
			if _, err := tx.ExecContext(ctx, "UPDATE console_accounts SET failures=?,locked_until=? WHERE identity_id=?", failures, locked, id); err != nil {
				return err
			}
			rejected = true
			return identityDenial(ctx, tx, now)
		}
		if r.locked > now.Unix() {
			rejected = true
			return identityDenial(ctx, tx, now)
		}
		if known != "" {
			passwordOK = r.confirmed == 1 && r.credential == known
		}
		if !passwordOK {
			return fail()
		}
		step := int64(0)
		if r.confirmed == 1 && code == "" {
			needed, session = true, ConsoleSession{Credential: r.credential}
			return nil
		}
		if r.confirmed == 1 {
			accepted, ok := matchTOTP(r.secret, code, now)
			if !ok || int64(accepted) <= r.lastStep {
				return fail()
			}
			step = int64(accepted)
		}
		if _, err := tx.ExecContext(ctx, "UPDATE identity_credentials SET not_before=?,not_after=? WHERE fingerprint=? AND identity_id=? AND revoked_at=0", now.Unix(), now.Add(consoleCredential).Unix(), r.credential, id); err != nil {
			return err
		}
		p, err := authenticateIdentity(ctx, tx, r.credential, now)
		if err != nil || p.ID != id {
			return fail()
		}
		if step == 0 {
			step = r.lastStep
		}
		if _, err := tx.ExecContext(ctx, "UPDATE console_accounts SET failures=0,locked_until=0,totp_last_step=? WHERE identity_id=?", step, id); err != nil {
			return err
		}
		onetime, err := onetimePassword(ctx, tx, id)
		if err != nil {
			return err
		}
		session = ConsoleSession{Principal: p, Credential: r.credential, Onetime: onetime}
		return nil
	})
	if err != nil || rejected {
		return ConsoleSession{}, ErrConsoleLogin
	}
	if needed {
		return session, ErrConsoleCodeNeeded
	}
	return session, nil
}

// BeginConsoleFactor creates a new, not yet confirmed TOTP secret for an
// account without a confirmed factor. The caller must hold a fresh password
// session for exactly this credential. It returns the otpauth URI to show once.
func (s *Store) BeginConsoleFactor(ctx context.Context, credential string, now time.Time) (string, error) {
	if s.schema < 21 || !validFingerprint(credential) || !validTime(now) {
		return "", errIdentity
	}
	var uri string
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := authenticateIdentity(ctx, tx, credential, now)
		if err != nil {
			return err
		}
		var confirmed int
		if err := tx.QueryRowContext(ctx, "SELECT totp_confirmed FROM console_accounts WHERE identity_id=? AND credential=?", p.ID, credential).Scan(&confirmed); err != nil || confirmed != 0 {
			return errIdentity
		}
		if onetime, err := onetimePassword(ctx, tx, p.ID); err != nil || onetime {
			return errIdentity
		}
		key, err := totp.Generate(totp.GenerateOpts{Issuer: totpIssuer, AccountName: p.ID, Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1, SecretSize: 20})
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE console_accounts SET totp_secret=? WHERE identity_id=?", key.Secret(), p.ID); err != nil {
			return err
		}
		uri = key.URL()
		return nil
	})
	return uri, err
}

// PendingConsoleFactor returns the URI of BeginConsoleFactor once more, so a
// mistyped code does not cost the entry in the app.
func (s *Store) PendingConsoleFactor(ctx context.Context, credential string) (string, error) {
	var id, secret string
	if s.schema < 26 || !validFingerprint(credential) || s.db.QueryRowContext(ctx, "SELECT identity_id,totp_secret FROM console_accounts WHERE credential=? AND totp_confirmed=0", credential).Scan(&id, &secret) != nil {
		return "", errIdentity
	}
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secret)
	if err != nil || len(raw) == 0 {
		return "", errIdentity
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: totpIssuer, AccountName: id, Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1, Secret: raw})
	if err != nil {
		return "", errIdentity
	}
	return key.URL(), nil
}

// ConfirmConsoleFactor activates the pending TOTP secret with a valid code. It
// asks for the password as well: whoever holds only an open session must not
// lock the owner out. It ends every session, so none that was opened by
// password alone goes on.
func (s *Store) ConfirmConsoleFactor(ctx context.Context, credential, code, password string, now time.Time) error {
	if _, factor, err := s.ConsoleSecurity(ctx, credential); err != nil || factor || !validTime(now) {
		return errIdentity
	}
	wrongCode := false
	err := s.withProof(ctx, credential, s.consoleProof(ctx, credential, password), now, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		var secret string
		if err := tx.QueryRowContext(ctx, "SELECT totp_secret FROM console_accounts WHERE identity_id=? AND totp_confirmed=0", p.ID).Scan(&secret); err != nil || secret == "" {
			return errIdentity
		}
		step, ok := matchTOTP(secret, code, now)
		if wrongCode = !ok; wrongCode {
			return nil
		}
		if err := systemEventsOpen(ctx, tx, 1); err != nil {
			return errIdentity
		}
		if _, err := tx.ExecContext(ctx, "UPDATE console_accounts SET totp_confirmed=1,totp_last_step=? WHERE identity_id=?", int64(step), p.ID); err != nil {
			return err
		}
		if err := endSessions(ctx, tx, p.ID, now); err != nil {
			return err
		}
		return vaultEvent(ctx, tx, p.ID, "user-factor", p.ID, "system.completed", true, now)
	})
	if err == nil && wrongCode {
		return ErrConsoleCode
	}
	return err
}

func validateConsoleAccounts(ctx context.Context, db schemaReader) error {
	var bad int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM console_accounts a JOIN identity_credentials c ON c.fingerprint=a.credential JOIN identities i ON i.id=a.identity_id WHERE c.identity_id!=a.identity_id OR i.role NOT IN ('administrator','backupoperator','auditor') OR (a.totp_confirmed=1 AND a.totp_secret='')").Scan(&bad); err != nil || bad != 0 {
		return errors.New("invalid console account")
	}
	return nil
}
