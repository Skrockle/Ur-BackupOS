package state

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"math/big"
	"strings"
	"time"

	"ur-backupos/internal/access"
)

// accountDisabled marks an account an administrator closed. It uses the
// lockout time, so every sign-in path refuses it without another field.
const accountDisabled int64 = 253402300799 // 9999-12-31

var (
	// ErrAccountSelf: nobody closes, demotes or resets the own account. The
	// acting administrator therefore always remains, and with that the last one.
	ErrAccountSelf = errors.New("own console account")
	// ErrAccountName: the name is taken, also by a removed account.
	ErrAccountName = errors.New("console account name is taken")
)

// AccountAction is one change to a console account.
type AccountAction string

const (
	AccountCreate  AccountAction = "user-create"
	AccountRights  AccountAction = "user-rights"
	AccountReset   AccountAction = "user-reset"
	AccountDisable AccountAction = "user-disable"
	AccountEnable  AccountAction = "user-enable"
	AccountRemove  AccountAction = "user-remove"
)

// ConsoleAccount is what the administration may show: no hash and no secret.
type ConsoleAccount struct {
	access.Principal
	Factor, Onetime, Disabled bool
	LockedUntil               time.Time // zero unless too many attempts failed
}

// OnetimePassword has 99 bits of entropy in four groups of five characters
// without look-alikes, so it can be typed from a screen.
func OnetimePassword() (string, error) {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	var b strings.Builder
	limit := big.NewInt(int64(len(alphabet)))
	for i := 0; i < 20; i++ {
		if i > 0 && i%5 == 0 {
			b.WriteByte('-')
		}
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", errors.New("generate password")
		}
		b.WriteByte(alphabet[n.Int64()])
	}
	return b.String(), nil
}

// ConsoleAccounts lists the accounts that are not removed.
func (s *Store) ConsoleAccounts(ctx context.Context, c VaultCaller, now time.Time) ([]ConsoleAccount, error) {
	if s.schema < 21 || !validTime(now) {
		return nil, errIdentity
	}
	var out []ConsoleAccount
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		out = nil
		p, err := vaultActor(ctx, tx, c, now)
		if err != nil || !p.Allows(access.ManageIdentities, access.Scope{}) {
			return errIdentity
		}
		rows, err := tx.QueryContext(ctx, "SELECT a.identity_id,a.totp_confirmed,EXISTS(SELECT 1 FROM console_onetime o WHERE o.identity_id=a.identity_id),a.locked_until FROM console_accounts a JOIN identities i ON i.id=a.identity_id WHERE i.state='active' ORDER BY a.identity_id LIMIT 257")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var a ConsoleAccount
			var locked int64
			if err = rows.Scan(&a.ID, &a.Factor, &a.Onetime, &locked); err != nil {
				return err
			}
			if a.Disabled = locked == accountDisabled; !a.Disabled && locked > now.Unix() {
				a.LockedUntil = time.Unix(locked, 0).UTC()
			}
			out = append(out, a)
		}
		if err = rows.Err(); err != nil {
			return err
		}
		rows.Close()
		for i := range out {
			if out[i].Principal, _, err = identityPrincipal(ctx, tx, out[i].ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// stepUp checks a proof inside the transaction of the critical change. A wrong
// one counts like a failed sign-in. ok is false when the caller must commit the
// counters and refuse.
func stepUp(ctx context.Context, tx *sql.Tx, id, credential string, proof consoleProof, now time.Time) (ok bool, err error) {
	var secret, hash string
	var factor bool
	var last, failures, locked int64
	if err = tx.QueryRowContext(ctx, "SELECT totp_secret,totp_confirmed,password_hash,totp_last_step,failures,locked_until FROM console_accounts WHERE identity_id=? AND credential=?", id, credential).Scan(&secret, &factor, &hash, &last, &failures, &locked); err != nil {
		return false, errIdentity
	}
	if onetime, err := onetimePassword(ctx, tx, id); err != nil || onetime {
		return false, errIdentity
	}
	if locked > now.Unix() {
		return false, nil
	}
	if factor {
		step, match := matchTOTP(secret, proof.given, now)
		if ok = match && int64(step) > last; ok {
			last = int64(step)
		}
	} else {
		ok = proof.password && proof.hash == hash
	}
	if ok {
		_, err = tx.ExecContext(ctx, "UPDATE console_accounts SET failures=0,totp_last_step=? WHERE identity_id=?", last, id)
		return err == nil, err
	}
	failures, locked = failures+1, 0
	if failures >= consoleFailuresMax {
		failures, locked = 0, now.Add(consoleLockout).Unix()
	}
	if _, err = tx.ExecContext(ctx, "UPDATE console_accounts SET failures=?,locked_until=? WHERE identity_id=?", failures, locked, id); err != nil {
		return false, err
	}
	return false, identityDenial(ctx, tx, now)
}

// endSessions replaces the console credential. Sessions hold the old one, so
// none of them opens anything again, not even the enrollment of a new factor.
func endSessions(ctx context.Context, tx *sql.Tx, id string, now time.Time) error {
	var old string
	if err := tx.QueryRowContext(ctx, "SELECT credential FROM console_accounts WHERE identity_id=?", id).Scan(&old); err != nil {
		return errIdentity
	}
	fresh := newConsoleCredential(id)
	if _, err := tx.ExecContext(ctx, "INSERT INTO identity_credentials(fingerprint,identity_id,not_before,not_after) VALUES(?,?,?,?)", fresh, id, now.Unix(), now.Add(consoleCredential).Unix()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE console_accounts SET credential=? WHERE identity_id=?", fresh, id); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, "DELETE FROM identity_credentials WHERE fingerprint=?", old)
	return err
}

func setAccountRights(ctx context.Context, tx *sql.Tx, p access.Principal) error {
	if _, err := tx.ExecContext(ctx, "UPDATE identities SET role=? WHERE id=?", string(p.Role), p.ID); err != nil {
		return err
	}
	for _, scope := range []struct {
		table string
		ids   []string
	}{{"identity_sources", p.SourceIDs}, {"identity_repositories", p.RepositoryIDs}} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+scope.table+" WHERE identity_id=?", p.ID); err != nil {
			return err
		}
		for _, id := range scope.ids {
			if _, err := tx.ExecContext(ctx, "INSERT INTO "+scope.table+" VALUES(?,?)", p.ID, id); err != nil {
				return errIdentity
			}
		}
	}
	return nil
}

// ChangeConsoleAccount is the way of the web console: the caller is a signed-in
// administrator who repeats the own proof, checked again inside the write
// transaction. Create and reset return a one-time password, which exists
// nowhere else; the first sign-in replaces it.
func (s *Store) ChangeConsoleAccount(ctx context.Context, c VaultCaller, given string, action AccountAction, target access.Principal, now time.Time) (string, error) {
	if s.schema < 22 || !validTime(now) || c.local || c.Bootstrap || c.job != nil || !validFingerprint(c.Fingerprint) || !validID(target.ID) || target.ID == "local-admin" {
		return "", errIdentity
	}
	if target.ID == c.Principal.ID {
		return "", ErrAccountSelf
	}
	if action == AccountCreate || action == AccountRights {
		if target.Validate() != nil || (target.Role != access.Administrator && target.Role != access.BackupOperator && target.Role != access.Auditor) {
			return "", errIdentity
		}
	}
	password, hash := "", ""
	if action == AccountCreate || action == AccountReset {
		var err error
		if password, err = OnetimePassword(); err != nil {
			return "", err
		}
		if hash, err = hashPassword(password); err != nil {
			return "", err
		}
	}
	proof := s.consoleProof(ctx, c.Fingerprint, given)
	rejected := false
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rejected = false
		if err := systemEventsOpen(ctx, tx, 1); err != nil {
			return errIdentity
		}
		actor, err := authenticateIdentity(ctx, tx, c.Fingerprint, now)
		if err != nil || actor.ID != c.Principal.ID || !actor.Allows(access.ManageIdentities, access.Scope{}) {
			return errIdentity
		}
		ok, err := stepUp(ctx, tx, actor.ID, c.Fingerprint, proof, now)
		if err != nil {
			return err
		}
		if !ok {
			rejected = true
			return nil
		}
		if err = s.applyAccountChange(ctx, tx, actor.ID, action, target, hash, now); err != nil {
			return err
		}
		return vaultEvent(ctx, tx, actor.ID, string(action), target.ID, "system.completed", true, now)
	})
	if err != nil {
		return "", err
	}
	if rejected {
		return "", ErrConsoleLogin
	}
	return password, nil
}

func (s *Store) applyAccountChange(ctx context.Context, tx *sql.Tx, actor string, action AccountAction, target access.Principal, hash string, now time.Time) error {
	if action == AccountCreate {
		var taken int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM identities WHERE id=?", target.ID).Scan(&taken); err != nil {
			return err
		}
		if taken != 0 {
			return ErrAccountName
		}
		return insertConsoleAccount(ctx, tx, actor, target, hash, now)
	}
	var active int
	if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM console_accounts a JOIN identities i ON i.id=a.identity_id WHERE i.id=? AND i.state='active'", target.ID).Scan(&active); err != nil || active != 1 {
		return errIdentity
	}
	switch action {
	case AccountRights:
		return setAccountRights(ctx, tx, target)
	case AccountReset:
		if _, err := tx.ExecContext(ctx, "UPDATE console_accounts SET password_hash=?,totp_secret='',totp_confirmed=0,totp_last_step=0,failures=0,locked_until=CASE locked_until WHEN ? THEN locked_until ELSE 0 END WHERE identity_id=?", hash, accountDisabled, target.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO console_onetime VALUES(?)", target.ID); err != nil {
			return err
		}
		if err := dropRecovery(ctx, tx, target.ID); err != nil {
			return err
		}
		if err := endSessions(ctx, tx, target.ID, now); err != nil {
			return err
		}
		return addIdentityEvent(ctx, tx, actor, target.ID, "credential.rotated", now, false)
	case AccountDisable:
		if _, err := tx.ExecContext(ctx, "UPDATE console_accounts SET failures=0,locked_until=? WHERE identity_id=?", accountDisabled, target.ID); err != nil {
			return err
		}
		return endSessions(ctx, tx, target.ID, now)
	case AccountEnable:
		_, err := tx.ExecContext(ctx, "UPDATE console_accounts SET failures=0,locked_until=0 WHERE identity_id=?", target.ID)
		return err
	case AccountRemove:
		if err := dropRecovery(ctx, tx, target.ID); err != nil {
			return err
		}
		return s.revokeIdentityTx(ctx, tx, target.ID, actor, now)
	}
	return errIdentity
}

// ChangeOwnPassword replaces the password of a signed-in account. It needs the
// old one and, with a second factor, a fresh code. It ends every session of
// the account.
func (s *Store) ChangeOwnPassword(ctx context.Context, credential, old, code, password string, now time.Time) error {
	if s.schema < 22 || !validFingerprint(credential) || !validTime(now) || len(old) > 256 {
		return errIdentity
	}
	if !validPassword(password) || password == old {
		return ErrConsolePassword
	}
	var current string
	if s.db.QueryRowContext(ctx, "SELECT password_hash FROM console_accounts WHERE credential=?", credential).Scan(&current) != nil {
		return errIdentity
	}
	known := checkPassword(current, old)
	proof := consoleProof{given: code, hash: current, password: known}
	if !known {
		// A wrong password counts like a wrong code, whatever the code was.
		proof.given = ""
	}
	hash, err := hashPassword(password)
	if err != nil {
		return err
	}
	rejected := false
	err = s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		rejected = false
		if err := systemEventsOpen(ctx, tx, 1); err != nil {
			return errIdentity
		}
		p, err := authenticateIdentity(ctx, tx, credential, now)
		if err != nil {
			return err
		}
		var stored string
		if err = tx.QueryRowContext(ctx, "SELECT password_hash FROM console_accounts WHERE identity_id=?", p.ID).Scan(&stored); err != nil || stored != current {
			return errIdentity
		}
		ok, err := stepUp(ctx, tx, p.ID, credential, proof, now)
		if err != nil {
			return err
		}
		if !ok {
			rejected = true
			return nil
		}
		if _, err = tx.ExecContext(ctx, "UPDATE console_accounts SET password_hash=? WHERE identity_id=?", hash, p.ID); err != nil {
			return err
		}
		if err = endSessions(ctx, tx, p.ID, now); err != nil {
			return err
		}
		if err = addIdentityEvent(ctx, tx, p.ID, p.ID, "credential.rotated", now, false); err != nil {
			return err
		}
		return vaultEvent(ctx, tx, p.ID, "user-password", p.ID, "system.completed", true, now)
	})
	if err != nil {
		return err
	}
	if rejected {
		return ErrConsoleLogin
	}
	return nil
}

// ErrNoAdministrator: the named account is no active administrator.
var ErrNoAdministrator = errors.New("no active administrator account of that name")

// RescueAdministrator is the way back in from the device itself, after the
// recovery key: a one-time password, no second factor, no lockout and no open
// session. Only an existing administrator qualifies;
// the names of those come back in any case.
func (s *Store) RescueAdministrator(ctx context.Context, id string, now time.Time) (password string, administrators []string, err error) {
	if s.schema < 22 || !validTime(now) || !validID(id) {
		return "", nil, errIdentity
	}
	if password, err = OnetimePassword(); err != nil {
		return "", nil, err
	}
	hash, err := hashPassword(password)
	if err != nil {
		return "", nil, err
	}
	err = s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		administrators = nil
		rows, err := tx.QueryContext(ctx, "SELECT a.identity_id FROM console_accounts a JOIN identities i ON i.id=a.identity_id WHERE i.state='active' AND i.role=? ORDER BY a.identity_id LIMIT 64", string(access.Administrator))
		if err != nil {
			return err
		}
		defer rows.Close()
		found := false
		for rows.Next() {
			var name string
			if err = rows.Scan(&name); err != nil {
				return err
			}
			administrators, found = append(administrators, name), found || name == id
		}
		if err = errors.Join(rows.Err(), rows.Close()); err != nil {
			return err
		}
		if !found {
			return ErrNoAdministrator
		}
		if err = s.applyAccountChange(ctx, tx, "local-admin", AccountEnable, access.Principal{ID: id}, "", now); err != nil {
			return err
		}
		if err = s.applyAccountChange(ctx, tx, "local-admin", AccountReset, access.Principal{ID: id}, hash, now); err != nil {
			return err
		}
		return vaultEvent(ctx, tx, "local-admin", string(AccountReset), id, "system.completed", true, now)
	})
	if err != nil {
		return "", administrators, err
	}
	return password, administrators, nil
}
