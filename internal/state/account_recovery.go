package state

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"ur-backupos/internal/access"
)

// Recovery by mail (docs/architecture/2026-12-28-recovery-mail.md): an account
// may name one address. A code sent there replaces a forgotten password, never
// the second factor.

// ErrRecoveryBusy: too many codes were sent within the hour.
var ErrRecoveryBusy = errors.New("too many recovery codes")

const (
	// RecoveryCodeValid is how long a sent code counts.
	RecoveryCodeValid = 15 * time.Minute
	recoveryTries     = 5
	recoveryPerHour   = 3
)

// consoleRecoveryTable: address is confirmed, pending is not. There is one code
// at a time, and purpose says what it is good for.
var consoleRecoveryTable = `CREATE TABLE console_recovery (
 identity_id TEXT PRIMARY KEY NOT NULL REFERENCES console_accounts(identity_id) ON DELETE RESTRICT,
 address TEXT NOT NULL CHECK(length(address) <= 254),
 pending TEXT NOT NULL CHECK(length(pending) <= 254),
 purpose TEXT NOT NULL CHECK(purpose IN ('','confirm','reset')),
 code_hash TEXT NOT NULL CHECK(length(code_hash) IN (0,64) AND (code_hash='')=(purpose='')),
 code_until INTEGER NOT NULL CHECK(code_until >= 0),
 tries INTEGER NOT NULL CHECK(tries >= 0),
 hour_start INTEGER NOT NULL CHECK(hour_start >= 0),
 hour_sent INTEGER NOT NULL CHECK(hour_sent >= 0)
) STRICT`

var tablesV27 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV26 {
		r[k] = v
	}
	r["console_recovery"] = consoleRecoveryTable
	return r
}()

func migrateRecoveryMailTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{consoleRecoveryTable, "PRAGMA user_version=27"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

type recoveryRow struct {
	address, pending, purpose, hash string
	until, tries, start, sent       int64
}

func readRecovery(ctx context.Context, tx *sql.Tx, id string) (r recoveryRow, err error) {
	err = tx.QueryRowContext(ctx, "SELECT address,pending,purpose,code_hash,code_until,tries,hour_start,hour_sent FROM console_recovery WHERE identity_id=?", id).Scan(&r.address, &r.pending, &r.purpose, &r.hash, &r.until, &r.tries, &r.start, &r.sent)
	return r, err
}

func writeRecovery(ctx context.Context, tx *sql.Tx, id string, r recoveryRow) error {
	_, err := tx.ExecContext(ctx, "INSERT OR REPLACE INTO console_recovery VALUES(?,?,?,?,?,?,?,?,?)", id, r.address, r.pending, r.purpose, r.hash, r.until, r.tries, r.start, r.sent)
	return err
}

func recoveryHash(id, purpose, code string) string {
	sum := sha256.Sum256([]byte("ubos-recovery-code-v1\x00" + id + "\x00" + purpose + "\x00" + code))
	return hex.EncodeToString(sum[:])
}

// issue makes a new code of eight digits. Few tries and few codes an hour are
// what protects it, not its length.
func (r *recoveryRow) issue(id, purpose string, now time.Time) (string, error) {
	// A clock that was set back must not lock the way out.
	if age := now.Unix() - r.start; age >= 3600 || age < 0 {
		r.start, r.sent = now.Unix(), 0
	}
	if r.sent >= recoveryPerHour {
		return "", ErrRecoveryBusy
	}
	n, err := rand.Int(rand.Reader, big.NewInt(100_000_000))
	if err != nil {
		return "", errors.New("generate code")
	}
	code := fmt.Sprintf("%08d", n)
	r.sent, r.purpose, r.hash, r.until, r.tries = r.sent+1, purpose, recoveryHash(id, purpose, code), now.Add(RecoveryCodeValid).Unix(), 0
	return code, nil
}

func (r *recoveryRow) match(id, purpose, code string, now time.Time) bool {
	code = strings.Join(strings.Fields(code), "")
	return r.purpose == purpose && r.tries < recoveryTries && now.Unix() < r.until && now.Unix() >= r.until-int64(RecoveryCodeValid/time.Second) &&
		subtle.ConstantTimeCompare([]byte(r.hash), []byte(recoveryHash(id, purpose, code))) == 1
}

func (r *recoveryRow) spend() { r.purpose, r.hash, r.until, r.tries = "", "", 0, 0 }

func validRecoveryAddress(a string) bool {
	return len(a) >= 3 && len(a) <= 254 && strings.Contains(a, "@") && !strings.ContainsFunc(a, func(r rune) bool { return r <= ' ' || r > '~' })
}

// RecoveryAddress returns the own confirmed address and one that still waits
// for its code.
func (s *Store) RecoveryAddress(ctx context.Context, credential string, now time.Time) (address, pending string, err error) {
	if s.schema < 27 || !validFingerprint(credential) || !validTime(now) {
		return "", "", errIdentity
	}
	err = s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := authenticateIdentity(ctx, tx, credential, now)
		if err != nil {
			return errIdentity
		}
		r, err := readRecovery(ctx, tx, p.ID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		address = r.address
		if r.purpose == "confirm" && now.Unix() < r.until {
			pending = r.pending
		}
		return err
	})
	return address, pending, err
}

// BeginRecoveryAddress stores a new address and returns the code to send there.
// Until the code comes back, the old address stays in force.
func (s *Store) BeginRecoveryAddress(ctx context.Context, credential, given, address string, now time.Time) (code string, err error) {
	if s.schema < 27 || !validFingerprint(credential) || !validTime(now) || !validRecoveryAddress(address) {
		return "", errIdentity
	}
	busy := false
	err = s.withProof(ctx, credential, s.consoleProof(ctx, credential, given), now, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if err := systemEventsOpen(ctx, tx, 1); err != nil {
			return errIdentity
		}
		r, err := readRecovery(ctx, tx, p.ID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if code, err = r.issue(p.ID, "confirm", now); err != nil {
			// The proof was accepted: its counters are committed.
			busy = errors.Is(err, ErrRecoveryBusy)
			if busy {
				return nil
			}
			return err
		}
		r.pending = address
		return writeRecovery(ctx, tx, p.ID, r)
	})
	if err == nil && busy {
		err = ErrRecoveryBusy
	}
	if err != nil {
		return "", err
	}
	return code, nil
}

// ConfirmRecoveryAddress puts the pending address into force.
func (s *Store) ConfirmRecoveryAddress(ctx context.Context, credential, code string, now time.Time) error {
	if s.schema < 27 || !validFingerprint(credential) || !validTime(now) {
		return errIdentity
	}
	rejected := false
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := authenticateIdentity(ctx, tx, credential, now)
		if err != nil {
			return errIdentity
		}
		r, err := readRecovery(ctx, tx, p.ID)
		if errors.Is(err, sql.ErrNoRows) {
			rejected = true
			return nil
		}
		if err != nil {
			return err
		}
		if rejected = !r.match(p.ID, "confirm", code, now) || r.pending == ""; rejected {
			r.tries++
			return writeRecovery(ctx, tx, p.ID, r)
		}
		if err = systemEventsOpen(ctx, tx, 1); err != nil {
			return errIdentity
		}
		r.address, r.pending = r.pending, ""
		r.spend()
		if err = writeRecovery(ctx, tx, p.ID, r); err != nil {
			return err
		}
		return vaultEvent(ctx, tx, p.ID, "user-mail", p.ID, "system.completed", true, now)
	})
	if err == nil && rejected {
		return ErrConsoleCode
	}
	return err
}

// RemoveRecoveryAddress closes the way by mail for the own account.
func (s *Store) RemoveRecoveryAddress(ctx context.Context, credential, given string, now time.Time) error {
	if s.schema < 27 || !validFingerprint(credential) || !validTime(now) {
		return errIdentity
	}
	return s.withProof(ctx, credential, s.consoleProof(ctx, credential, given), now, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if err := systemEventsOpen(ctx, tx, 1); err != nil {
			return errIdentity
		}
		if err := dropRecovery(ctx, tx, p.ID); err != nil {
			return err
		}
		return vaultEvent(ctx, tx, p.ID, "user-mail-removed", p.ID, "system.completed", true, now)
	})
}

// dropRecovery goes with every reset by somebody else: whoever had taken the
// account must not come back through an address they left there.
func dropRecovery(ctx context.Context, tx *sql.Tx, id string) error {
	_, err := tx.ExecContext(ctx, "DELETE FROM console_recovery WHERE identity_id=?", id)
	return err
}

// RequestPasswordCode returns where to send a code. An empty address means that
// nothing is to be sent; the caller must not tell anybody.
func (s *Store) RequestPasswordCode(ctx context.Context, id string, now time.Time) (address, code string, err error) {
	if s.schema < 27 || !validTime(now) {
		return "", "", errIdentity
	}
	if !validID(id) {
		return "", "", nil
	}
	err = s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		address, code = "", ""
		if err := systemEventsOpen(ctx, tx, 1); err != nil {
			return errIdentity
		}
		open, err := recoveryAllowed(ctx, tx, id)
		if err != nil || !open {
			return err
		}
		r, err := readRecovery(ctx, tx, id)
		if errors.Is(err, sql.ErrNoRows) || err == nil && r.address == "" {
			return nil
		}
		if err != nil {
			return err
		}
		if code, err = r.issue(id, "reset", now); errors.Is(err, ErrRecoveryBusy) {
			return nil
		} else if err != nil {
			return err
		}
		address = r.address
		if err = writeRecovery(ctx, tx, id, r); err != nil {
			return err
		}
		return vaultEvent(ctx, tx, id, "user-recovery-code", id, "system.completed", true, now)
	})
	if err != nil {
		return "", "", err
	}
	return address, code, nil
}

// recoveryAllowed: an active account that no administrator has closed.
func recoveryAllowed(ctx context.Context, tx *sql.Tx, id string) (open bool, err error) {
	err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM console_accounts a JOIN identities i ON i.id=a.identity_id WHERE a.identity_id=? AND i.state='active' AND a.locked_until!=?)", id, accountDisabled).Scan(&open)
	return open, err
}

// RecoverPassword sets a new password with the code from the mail and, if the
// account has a second factor, a code from the app. It lifts a lockout and ends
// every session. Whatever is wrong, the answer is the same.
func (s *Store) RecoverPassword(ctx context.Context, id, code, app, password string, now time.Time) error {
	if s.schema < 27 || !validTime(now) {
		return errIdentity
	}
	if !validPassword(password) {
		return ErrConsolePassword
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	rejected := false
	err = s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rejected = true
		open, err := false, error(nil)
		if validID(id) {
			open, err = recoveryAllowed(ctx, tx, id)
		}
		if err != nil {
			return err
		}
		if !open {
			return identityDenial(ctx, tx, now)
		}
		r, err := readRecovery(ctx, tx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return identityDenial(ctx, tx, now)
		}
		if err != nil {
			return err
		}
		var secret string
		var factor bool
		var last int64
		if err = tx.QueryRowContext(ctx, "SELECT totp_secret,totp_confirmed,totp_last_step FROM console_accounts WHERE identity_id=?", id).Scan(&secret, &factor, &last); err != nil {
			return err
		}
		ok := r.address != "" && r.match(id, "reset", code, now)
		if factor {
			step, match := matchTOTP(secret, app, now)
			if match = match && int64(step) > last; match && ok {
				last = int64(step)
			}
			ok = ok && match
		}
		if !ok {
			// A guess must not use up the code for a new address.
			if r.purpose == "reset" {
				r.tries++
				if err = writeRecovery(ctx, tx, id, r); err != nil {
					return err
				}
			}
			return identityDenial(ctx, tx, now)
		}
		rejected = false
		if err = systemEventsOpen(ctx, tx, 1); err != nil {
			return errIdentity
		}
		r.spend()
		if err = writeRecovery(ctx, tx, id, r); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE console_accounts SET password_hash=?,totp_last_step=?,failures=0,locked_until=0 WHERE identity_id=?", hash, last, id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "DELETE FROM console_onetime WHERE identity_id=?", id); err != nil {
			return err
		}
		if err = endSessions(ctx, tx, id, now); err != nil {
			return err
		}
		if err = addIdentityEvent(ctx, tx, id, id, "credential.rotated", now, false); err != nil {
			return err
		}
		return vaultEvent(ctx, tx, id, "user-recovery", id, "system.completed", true, now)
	})
	if err != nil {
		return err
	}
	if rejected {
		return ErrConsoleLogin
	}
	return nil
}
