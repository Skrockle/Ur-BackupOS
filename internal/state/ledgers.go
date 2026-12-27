package state

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The limits hold ten years of eight computers with one backup a day, with
// room to spare. Nothing below is ever deleted to make space, see
// docs/architecture/2026-12-27-ledger-limits.md. They are variables only so
// that tests can reach them.
var (
	maxVaultEvents         int64 = 1 << 20
	maxIdentityEvents      int64 = 1 << 17
	maxIdentityCredentials       = 1 << 16
	maxIdentityInvitations       = 1 << 16
	maxJobs                      = 1 << 16
)

const (
	pageBytes = 4096
	// maxDatabaseBytes stays below the 256 MiB that a copy of the settings
	// takes for one file.
	maxDatabaseBytes = 240 << 20
	maxDatabasePages = maxDatabaseBytes / pageBytes

	// reservedVaultEvents are kept for people: when the ledger runs full, no
	// key is released any more, but an administrator still gets in and can see
	// why. Tests lower the limit, so the reserve is at most an eighth of it.
	reservedVaultEvents = 4096

	// reservedPages (8 MiB) do the same for the file.
	reservedPages = 2048

	// deniedEventsPerHour bounds what rejected callers can write. All of them
	// are counted; only the first ones of an hour get an entry of their own.
	deniedEventsPerHour = 4
	deniedEventsWindow  = 1024
)

// ErrLedgerFull: the ledger of security events takes no further entry.
var ErrLedgerFull = errors.New("security ledger is full")

// ledgerUsed is the number of entries. Sequences have no gaps, so both ends
// suffice; counting would read the whole ledger with every new entry.
func ledgerUsed(ctx context.Context, db schemaReader, table string) (int64, error) {
	var used int64
	err := db.QueryRowContext(ctx, "SELECT coalesce((SELECT max(seq) FROM "+table+")-(SELECT min(seq) FROM "+table+")+1,0)").Scan(&used)
	return used, err
}

// vaultRoom checks that the ledger takes entries of this action.
func vaultRoom(ctx context.Context, db schemaReader, action string, entries int64) error {
	used, err := ledgerUsed(ctx, db, "vault_events")
	if err != nil {
		return errVault
	}
	limit := maxVaultEvents
	switch action {
	case "secret.released", "identity.denied", "restore.requested", "catalog.requested", "retention.requested":
		limit -= min(reservedVaultEvents, maxVaultEvents/8)
	}
	if used+entries > limit {
		return ErrLedgerFull
	}
	if limit < maxVaultEvents {
		return fileRoom(ctx, db)
	}
	return nil
}

// fileRoom keeps the last part of the state file for people as well.
func fileRoom(ctx context.Context, db schemaReader) error {
	used, err := pagesUsed(ctx, db)
	if err != nil {
		return errVault
	}
	if used > maxDatabasePages-reservedPages {
		return ErrLedgerFull
	}
	return nil
}

func pagesUsed(ctx context.Context, db schemaReader) (int64, error) {
	var pages, free int64
	if err := db.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pages); err != nil {
		return 0, err
	}
	err := db.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&free)
	return pages - free, err
}

// denialNoted tells whether this hour already has its entries. It looks at the
// end of the ledger only.
func denialNoted(ctx context.Context, tx *sql.Tx, now time.Time) (bool, error) {
	var n int
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM vault_events WHERE seq>(SELECT max(seq) FROM vault_events)-? AND action='identity.denied' AND occurred>?", deniedEventsWindow, now.Add(-time.Hour).Unix()).Scan(&n)
	return n >= deniedEventsPerHour, err
}

// LedgerUse is how full one bounded record of the state is.
type LedgerUse struct {
	Name  string `json:"name"`
	Used  int64  `json:"used"`
	Limit int64  `json:"limit"`
	// FullAt is the UTC unix second at which it is full if it goes on like in
	// the last 90 days; 0 if that is not known.
	FullAt int64 `json:"full_at,omitempty"`
}

// Percent is the fill level, rounded down.
func (u LedgerUse) Percent() int {
	if u.Limit < 1 {
		return 0
	}
	return int(u.Used * 100 / u.Limit)
}

// LedgerWarnPercent is the fill level from which a record needs attention.
const LedgerWarnPercent = 80

// Warn tells whether the record needs attention.
func (u LedgerUse) Warn() bool { return u.Percent() >= LedgerWarnPercent }

const (
	LedgerVaultEvents    = "vault_events"
	LedgerIdentityEvents = "identity_events"
	LedgerCredentials    = "identity_credentials"
	LedgerInvitations    = "identity_invitations"
	LedgerJobs           = "jobs"
	LedgerStateFile      = "state_file" // bytes

	ledgerSpan    = 90 * 24 * time.Hour
	ledgerMinSpan = 30 * 24 * time.Hour
)

// LedgerUsage reports every record that ends at a limit and the
// state file itself. It changes nothing.
func (s *Store) LedgerUsage(ctx context.Context, now time.Time) ([]LedgerUse, error) {
	if !validTime(now) {
		return nil, errAudit
	}
	var out []LedgerUse
	err := s.transaction(ctx, func(ctx context.Context, tx *sql.Tx) error {
		for _, l := range []struct {
			name  string
			limit int64
		}{{LedgerVaultEvents, maxVaultEvents}, {LedgerIdentityEvents, maxIdentityEvents}} {
			used, err := ledgerUsed(ctx, tx, l.name)
			if err != nil {
				return err
			}
			full, err := ledgerFullAt(ctx, tx, l.name, used, l.limit, now)
			if err != nil {
				return err
			}
			out = append(out, LedgerUse{l.name, used, l.limit, full})
		}
		for _, l := range []struct {
			name  string
			limit int
		}{{LedgerCredentials, maxIdentityCredentials}, {LedgerInvitations, maxIdentityInvitations}, {LedgerJobs, maxJobs}} {
			var used int64
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM "+l.name).Scan(&used); err != nil {
				return err
			}
			out = append(out, LedgerUse{Name: l.name, Used: used, Limit: int64(l.limit)})
		}
		pages, err := pagesUsed(ctx, tx)
		if err != nil {
			return err
		}
		out = append(out, LedgerUse{Name: LedgerStateFile, Used: pages * pageBytes, Limit: maxDatabaseBytes})
		return nil
	})
	if err != nil {
		return nil, errAudit
	}
	return out, nil
}

// ledgerFullAt extends the last 90 days. With less than 30 days of entries, or
// a date beyond fifty years, it stays unknown.
func ledgerFullAt(ctx context.Context, tx *sql.Tx, table string, used, limit int64, now time.Time) (int64, error) {
	if used == 0 {
		return 0, nil
	}
	// The entries are in order of time, so the start of the span is found by
	// halving instead of reading them all.
	var first, last int64
	if err := tx.QueryRowContext(ctx, "SELECT (SELECT min(seq) FROM "+table+"),(SELECT max(seq) FROM "+table+")").Scan(&first, &last); err != nil {
		return 0, err
	}
	at := func(seq int64) (t int64, err error) {
		err = tx.QueryRowContext(ctx, "SELECT occurred FROM "+table+" WHERE seq=?", seq).Scan(&t)
		return
	}
	from := now.Add(-ledgerSpan).Unix()
	low, high := first, last
	for low < high {
		mid := low + (high-low)/2
		t, err := at(mid)
		if err != nil {
			return 0, err
		}
		if t < from {
			low = mid + 1
		} else {
			high = mid
		}
	}
	start, err := at(low)
	if err != nil {
		return 0, err
	}
	// A quiet stretch at the start of the span counts as well.
	if low > first {
		start = from
	}
	span := now.Unix() - start
	added := last - low + 1
	if span < int64(ledgerMinSpan/time.Second) || added < 1 {
		return 0, nil
	}
	left := max(limit-used, 0)
	wait := float64(left) * float64(span) / float64(added)
	if wait > float64(50*365*24*3600) {
		return 0, nil
	}
	return now.Unix() + int64(wait), nil
}

// VaultAuditAll returns the whole ledger, oldest first, for the local export.
func (s *Store) VaultAuditAll(ctx context.Context, c VaultCaller) ([]VaultEvent, error) {
	var out []VaultEvent
	for before := int64(0); ; {
		page, _, err := s.VaultAuditPage(ctx, c, AuditQuery{Before: before, Limit: maxAuditRead})
		if err != nil {
			return nil, err
		}
		out = append(out, page...)
		if len(page) < maxAuditRead {
			slices.Reverse(out)
			return out, nil
		}
		before = int64(page[len(page)-1].Sequence)
	}
}

// IdentityAuditAll does the same for the identities.
func (s *Store) IdentityAuditAll(ctx context.Context) (IdentityAudit, error) {
	events := []IdentityEvent{}
	for before := int64(0); ; {
		page, _, err := s.IdentityAuditPage(ctx, AuditQuery{Before: before, Limit: maxAuditRead})
		if err != nil {
			return IdentityAudit{}, err
		}
		events = append(events, page.Events...)
		if len(page.Events) < maxAuditRead {
			slices.Reverse(events)
			page.Events = events
			return page, nil
		}
		before = page.Events[len(page.Events)-1].Sequence
	}
}

// Indexes of schema 25: the two questions that would otherwise read the whole
// ledger, and the jobs that are not finished.
var ledgerIndexes = []string{"vault_events_release", "vault_events_system", "job_runs_open"}

var tablesV25 = func() map[string]string {
	r := map[string]string{}
	for k, v := range tablesV24 {
		r[k] = v
	}
	r["vault_events_release"] = `CREATE INDEX vault_events_release ON vault_events(job_id) WHERE action='secret.released'`
	r["vault_events_system"] = `CREATE INDEX vault_events_system ON vault_events(occurred) WHERE action='system.completed'`
	r["job_runs_open"] = `CREATE INDEX job_runs_open ON job_runs(state) WHERE state IN ('queued','running','reconciling')`
	return r
}()

// migrateLedgersTx adds the indexes. Every record stays as it is. The new
// version number keeps older programs, which end at 8192 entries, away.
func migrateLedgersTx(ctx context.Context, tx *sql.Tx) error {
	for _, name := range ledgerIndexes {
		if _, err := tx.ExecContext(ctx, tablesV25[name]); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, "PRAGMA user_version=25")
	return err
}

func schemaKind(definition string) string {
	if strings.HasPrefix(definition, "CREATE INDEX ") {
		return "index"
	}
	return "table"
}

func maxPagesPragma() string { return fmt.Sprintf("max_page_count(%d)", maxDatabasePages) }
