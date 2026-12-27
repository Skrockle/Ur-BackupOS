package state

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"ur-backupos/internal/access"
)

// ErrSetupClosed: the first administrator exists already, or this appliance
// never offered to create one.
var ErrSetupClosed = errors.New("first setup is closed")

// applianceSetupTable holds one row from the first start until the first
// administrator exists. Only a new appliance writes it, so a lost or foreign
// state never offers the setup again.
var applianceSetupTable = `CREATE TABLE appliance_setup (id INTEGER PRIMARY KEY NOT NULL CHECK(id=1), opened INTEGER NOT NULL CHECK(opened>0)) STRICT`

// consoleOnetimeTable names the accounts whose password somebody else set or
// read. Such a password opens nothing but the form for an own one.
var consoleOnetimeTable = `CREATE TABLE console_onetime (identity_id TEXT PRIMARY KEY NOT NULL REFERENCES console_accounts(identity_id) ON DELETE RESTRICT) STRICT`

var tablesV26 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV25 {
		r[k] = v
	}
	r["appliance_setup"] = applianceSetupTable
	r["console_onetime"] = consoleOnetimeTable
	return r
}()

// migrateFirstRunTx: until now every account without second factor still had
// the password it was created with.
func migrateFirstRunTx(ctx context.Context, tx *sql.Tx) error {
	for _, q := range []string{applianceSetupTable, consoleOnetimeTable, "INSERT INTO console_onetime SELECT identity_id FROM console_accounts WHERE totp_confirmed=0", "PRAGMA user_version=26"} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	return nil
}

// OpenSetup lets the web console create the first administrator. Only
// appliance-init calls it, on the state it has just made.
func (s *Store) OpenSetup(ctx context.Context, now time.Time) error {
	if s.schema < 26 || !validTime(now) {
		return errIdentity
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var known int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM identities").Scan(&known); err != nil || known != 0 {
			return ErrSetupClosed
		}
		_, err := tx.ExecContext(ctx, "INSERT INTO appliance_setup VALUES(1,?)", now.Unix())
		return err
	})
}

func setupOpen(ctx context.Context, tx *sql.Tx) (bool, error) {
	var open bool
	err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM appliance_setup) AND NOT EXISTS(SELECT 1 FROM console_accounts)").Scan(&open)
	return open, err
}

// Setup says whether the first administrator may still be created and, if
// not, when the first account came to be.
func (s *Store) Setup(ctx context.Context) (open bool, completed time.Time, err error) {
	if s.schema < 26 {
		return false, time.Time{}, errIdentity
	}
	err = s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		var first int64
		if open, err = setupOpen(ctx, tx); err != nil {
			return err
		}
		if err := tx.QueryRowContext(ctx, "SELECT COALESCE(MIN(created),0) FROM console_accounts").Scan(&first); err != nil {
			return err
		}
		if first > 0 {
			completed = time.Unix(first, 0).UTC()
		}
		return nil
	})
	if err != nil {
		return false, time.Time{}, err
	}
	return open, completed, nil
}

// CompleteSetup creates the first administrator and closes the setup in one
// step: of two at the same time exactly one succeeds.
func (s *Store) CompleteSetup(ctx context.Context, id, password string, now time.Time) error {
	if s.schema < 26 || !validTime(now) || !validID(id) || id == "local-admin" {
		return errIdentity
	}
	if !validPassword(password) {
		return ErrConsolePassword
	}
	if open, _, err := s.Setup(ctx); err != nil {
		return err
	} else if !open {
		return ErrSetupClosed
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		if err := systemEventsOpen(ctx, tx, 1); err != nil {
			return errIdentity
		}
		if open, err := setupOpen(ctx, tx); err != nil {
			return err
		} else if !open {
			return ErrSetupClosed
		}
		if err := insertConsoleAccount(ctx, tx, id, access.Principal{ID: id, Role: access.Administrator}, hash, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM console_onetime WHERE identity_id=?", id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM appliance_setup"); err != nil {
			return err
		}
		return vaultEvent(ctx, tx, id, "appliance-setup", id, "system.completed", true, now)
	})
}

func onetimePassword(ctx context.Context, tx *sql.Tx, id string) (onetime bool, err error) {
	err = tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM console_onetime WHERE identity_id=?)", id).Scan(&onetime)
	return onetime, err
}

// ConsoleSecurity says what a signed-in account has: a password that still has
// to be replaced, and a second factor.
func (s *Store) ConsoleSecurity(ctx context.Context, credential string) (onetime, factor bool, err error) {
	if s.schema < 26 || !validFingerprint(credential) {
		return false, false, errIdentity
	}
	if err = s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM console_onetime o WHERE o.identity_id=a.identity_id),a.totp_confirmed FROM console_accounts a WHERE a.credential=?", credential).Scan(&onetime, &factor); err != nil {
		return false, false, errIdentity
	}
	return onetime, factor, nil
}

// ReplaceOnetimePassword gives an account its own password at the first
// sign-in. It ends every session of the account.
func (s *Store) ReplaceOnetimePassword(ctx context.Context, credential, password string, now time.Time) error {
	if s.schema < 26 || !validFingerprint(credential) || !validTime(now) {
		return errIdentity
	}
	if !validPassword(password) {
		return ErrConsolePassword
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	return s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		p, err := authenticateIdentity(ctx, tx, credential, now)
		if err != nil {
			return err
		}
		if onetime, err := onetimePassword(ctx, tx, p.ID); err != nil || !onetime {
			return errIdentity
		}
		var old string
		if err := tx.QueryRowContext(ctx, "SELECT password_hash FROM console_accounts WHERE identity_id=? AND credential=?", p.ID, credential).Scan(&old); err != nil {
			return errIdentity
		}
		if checkPassword(old, password) {
			return ErrConsolePassword
		}
		if _, err := tx.ExecContext(ctx, "UPDATE console_accounts SET password_hash=? WHERE identity_id=?", hash, p.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM console_onetime WHERE identity_id=?", p.ID); err != nil {
			return err
		}
		if err := endSessions(ctx, tx, p.ID, now); err != nil {
			return err
		}
		return addIdentityEvent(ctx, tx, p.ID, p.ID, "credential.rotated", now, false)
	})
}

// consoleProof is what an account repeats before a critical step: a fresh code
// if it has a second factor, else its password. The password is checked before
// the write transaction, because that takes long on purpose.
type consoleProof struct {
	given, hash string
	password    bool
}

func (s *Store) consoleProof(ctx context.Context, credential, given string) consoleProof {
	p := consoleProof{given: given}
	var factor bool
	if len(given) > 256 || s.db.QueryRowContext(ctx, "SELECT password_hash,totp_confirmed FROM console_accounts WHERE credential=?", credential).Scan(&p.hash, &factor) != nil || factor {
		return p
	}
	p.password = checkPassword(p.hash, given)
	return p
}

// ConfirmConsoleProof asks a signed-in account for its app code, or for its
// password if it has no second factor, before a step that a stolen session
// must not take. Every page with such a step uses it. A wrong answer counts
// like a failed sign-in. The step itself is recorded by RequestSystemChange.
func (s *Store) ConfirmConsoleProof(ctx context.Context, credential, given string, now time.Time) error {
	if s.schema < 26 || !validTime(now) || !validFingerprint(credential) {
		return errIdentity
	}
	return s.withProof(ctx, credential, s.consoleProof(ctx, credential, given), now, nil)
}

// withProof runs change in the transaction that accepted the proof. A refused
// proof commits its counters.
func (s *Store) withProof(ctx context.Context, credential string, proof consoleProof, now time.Time, change func(context.Context, *sql.Tx, access.Principal) error) error {
	accepted := false
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		accepted = false
		p, err := authenticateIdentity(ctx, tx, credential, now)
		if err != nil {
			return errIdentity
		}
		if accepted, err = stepUp(ctx, tx, p.ID, credential, proof, now); err != nil || !accepted || change == nil {
			return err
		}
		return change(ctx, tx, p)
	})
	if err != nil {
		return err
	}
	if !accepted {
		return ErrConsoleLogin
	}
	return nil
}

// RemoveConsoleFactor needs a code of the factor itself; without it only the
// emergency menu or another administrator helps. It ends every session.
func (s *Store) RemoveConsoleFactor(ctx context.Context, credential, code string, now time.Time) error {
	if _, factor, err := s.ConsoleSecurity(ctx, credential); err != nil || !factor || !validTime(now) {
		return errIdentity
	}
	return s.withProof(ctx, credential, consoleProof{given: code}, now, func(ctx context.Context, tx *sql.Tx, p access.Principal) error {
		if err := systemEventsOpen(ctx, tx, 1); err != nil {
			return errIdentity
		}
		if _, err := tx.ExecContext(ctx, "UPDATE console_accounts SET totp_secret='',totp_confirmed=0,totp_last_step=0 WHERE identity_id=?", p.ID); err != nil {
			return err
		}
		if err := endSessions(ctx, tx, p.ID, now); err != nil {
			return err
		}
		return vaultEvent(ctx, tx, p.ID, "user-factor-removed", p.ID, "system.completed", true, now)
	})
}
