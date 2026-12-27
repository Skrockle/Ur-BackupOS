package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Reasons of a refused request. The list is closed, nothing of the request
// itself is recorded.
const (
	DeniedAccess  = "access"  // not allowed, or an unknown object
	DeniedRequest = "request" // malformed
	DeniedSession = "session" // the certificate or session has ended
)

// Denied says whose request was refused. The certificate or the identity was
// verified by the server; both empty means nobody known.
type Denied struct {
	Fingerprint string
	ID          string
	Reason      string
}

const (
	// deniedEntries is how many refusals of one requester and reason get an
	// entry of their own within deniedWindow. The others are held back and
	// named by the next entry, with their number and first and last time.
	deniedEntries = 4
	deniedWindow  = time.Hour
	// deniedRequesters bounds the identities with entries of their own within
	// one window; further ones share an entry, as do all unknown requesters.
	deniedRequesters = 16

	unknownRequester = "unverified"
	otherRequesters  = "further-identities"
)

const denialGroupTable = `CREATE TABLE identity_denial_groups (
 actor TEXT NOT NULL CHECK(length(actor) BETWEEN 1 AND 64),
 reason TEXT NOT NULL CHECK(reason IN ('access','request','session')),
 opened INTEGER NOT NULL CHECK(opened>0),
 entries INTEGER NOT NULL CHECK(entries>0),
 held INTEGER NOT NULL CHECK(held>=0),
 first_at INTEGER NOT NULL CHECK(first_at>=0),
 last_at INTEGER NOT NULL CHECK(last_at>=0),
 PRIMARY KEY(actor,reason)
) STRICT`

type denialGroup struct{ opened, entries, held, first, last int64 }

func readDenialGroup(ctx context.Context, tx *sql.Tx, actor, reason string, now time.Time) (g denialGroup, open bool, err error) {
	err = tx.QueryRowContext(ctx, "SELECT opened,entries,held,first_at,last_at FROM identity_denial_groups WHERE actor=? AND reason=?", actor, reason).Scan(&g.opened, &g.entries, &g.held, &g.first, &g.last)
	if errors.Is(err, sql.ErrNoRows) {
		return g, false, nil
	}
	// A clock that was set back must not hold the window open for long.
	age := now.Unix() - g.opened
	return g, err == nil && max(age, -age) < int64(deniedWindow/time.Second), err
}

// noteDenialTx writes the entry of a refusal or holds it back.
func noteDenialTx(ctx context.Context, tx *sql.Tx, by Denied, now time.Time) error {
	actor := unknownRequester
	if validFingerprint(by.Fingerprint) {
		// Replaced and revoked certificates still name their computer.
		if err := tx.QueryRowContext(ctx, "SELECT identity_id FROM identity_credentials WHERE fingerprint=?", by.Fingerprint).Scan(&actor); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
	} else if by.ID != "" {
		var known int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM identities WHERE id=?", by.ID).Scan(&known); err != nil {
			return err
		}
		if known != 0 {
			actor = by.ID
		}
	}
	reason := by.Reason
	if reason != DeniedRequest && reason != DeniedSession {
		reason = DeniedAccess
	}
	g, open, err := readDenialGroup(ctx, tx, actor, reason, now)
	if err != nil {
		return err
	}
	if !open && actor != unknownRequester {
		var others, own int
		if err = tx.QueryRowContext(ctx, "SELECT count(DISTINCT actor),coalesce(sum(actor=?),0) FROM identity_denial_groups WHERE opened>? AND actor NOT IN (?,?)", actor, now.Add(-deniedWindow).Unix(), unknownRequester, otherRequesters).Scan(&others, &own); err != nil {
			return err
		}
		if others >= deniedRequesters && own == 0 {
			actor = otherRequesters
			if g, open, err = readDenialGroup(ctx, tx, actor, reason, now); err != nil {
				return err
			}
		}
	}
	if open && g.entries >= deniedEntries {
		if g.held == 0 {
			g.first = now.Unix()
		}
		g.held, g.last = g.held+1, now.Unix()
	} else {
		summary := ""
		if g.held > 0 {
			summary = fmt.Sprintf("%d-%d-%d", g.held, g.first, g.last)
		}
		if err = vaultEvent(ctx, tx, actor, reason, summary, "identity.denied", false, now.UTC()); err != nil {
			return err
		}
		if !open {
			g = denialGroup{opened: now.Unix()}
		}
		g.entries++
		g.held, g.first, g.last = 0, 0, 0
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO identity_denial_groups VALUES(?,?,?,?,?,?,?) ON CONFLICT(actor,reason) DO UPDATE SET opened=excluded.opened,entries=excluded.entries,held=excluded.held,first_at=excluded.first_at,last_at=excluded.last_at", actor, reason, g.opened, g.entries, g.held, g.first, g.last)
	return err
}

// HeldDenials reads the refusals that an entry stands for besides its own.
func HeldDenials(e VaultEvent) (count int, first, last time.Time, ok bool) {
	parts := strings.Split(e.JobID, "-")
	if e.Action != "identity.denied" || len(parts) != 3 {
		return 0, first, last, false
	}
	var n [3]int64
	for i, p := range parts {
		v, err := strconv.ParseInt(p, 10, 64)
		if err != nil || v < 1 {
			return 0, first, last, false
		}
		n[i] = v
	}
	return int(n[0]), time.Unix(n[1], 0).UTC(), time.Unix(n[2], 0).UTC(), true
}

func validateDenialGroups(ctx context.Context, db schemaReader) error {
	rows, err := db.QueryContext(ctx, "SELECT actor,opened,held,first_at,last_at FROM identity_denial_groups")
	if err != nil {
		return err
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var actor string
		var g denialGroup
		if err = rows.Scan(&actor, &g.opened, &g.held, &g.first, &g.last); err != nil {
			return err
		}
		if count++; count > 3*(maxIdentities+2) || !validID(actor) || !validTime(time.Unix(g.opened, 0)) || g.held > 0 && (!validTime(time.Unix(g.first, 0)) || !validTime(time.Unix(g.last, 0))) {
			return errors.New("invalid denial groups")
		}
	}
	return rows.Err()
}
