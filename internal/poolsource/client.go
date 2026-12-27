package poolsource

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"ur-backupos/internal/restic"
	"ur-backupos/internal/rustfsiam"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// staleAfter is longer than the helper's own time limit: after it, a request
// without a result is treated as interrupted.
const staleAfter = 5 * time.Minute

// ErrBusy reports that the helper still works for another source.
var ErrBusy = errors.New("pool helper is busy with another source")

// Client is the server side of the spool.
type Client struct {
	Dir      string // private spool directory
	Endpoint string // engine endpoint of the unit; an answer must name the same
	VaultDir string // vault key bundle: identity.txt and recipient.txt
	Now      func() time.Time
	mu       sync.Mutex
}

// Plan is what the administrator chose for one source.
type Plan struct {
	SourceID, RepositoryID string
	RetentionDays          int
	QuotaBytes             uint64
}

// Progress is the state after one Advance: Done with the binding fragment, or
// the step the helper is at, or Failed with its reason.
type Progress struct {
	Done, Failed bool
	Step, Reason string
	Result       rustfsiam.Result
}

func (p Plan) matches(r request) bool {
	return r.SourceID == p.SourceID && r.RepositoryID == p.RepositoryID && r.RetentionDays == p.RetentionDays && r.QuotaBytes == p.QuotaBytes
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now().UTC()
}

// Advance does the next step for the plan and may be repeated at any time:
// it submits a request, waits for the helper, takes a finished answer into
// the vault, or asks for a new user when an answer was lost. The vault decides
// what is complete; the spool only carries work in progress. After a failure
// it changes nothing until retry is set.
func (c *Client) Advance(ctx context.Context, store rustfsiam.Store, caller state.VaultCaller, p Plan, retry bool) (Progress, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if info, err := os.Lstat(c.Dir); err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return Progress{}, errors.New("pool helper spool unavailable")
	}
	if !(request{Format: format, ID: "00000000000000000000000000000000", SourceID: p.SourceID, RepositoryID: p.RepositoryID, RetentionDays: p.RetentionDays, QuotaBytes: p.QuotaBytes}).valid(c.Endpoint) {
		return Progress{}, errors.New("source plan outside the allowed limits")
	}
	if err := rustfsiam.Registered(ctx, store, p.SourceID, p.RepositoryID); err != nil {
		return Progress{}, err
	}
	refs, complete, err := rustfsiam.SourceKeyReferences(ctx, store, caller, p.SourceID, p.RepositoryID)
	if err != nil {
		return Progress{}, err
	}
	var last request
	requested := readJSON(c.Dir, requestFile, &last) == nil && last.valid(c.Endpoint)
	if complete {
		if requested && last.SourceID == p.SourceID {
			// The keys are in the vault; the encrypted copy is no longer needed.
			if err = os.Remove(filepath.Join(c.Dir, answerFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return Progress{}, errors.New("used answer not removed")
			}
		}
		return Progress{Done: true, Step: "done", Result: c.result(p, refs)}, nil
	}
	var st status
	answered := requested && readJSON(c.Dir, statusFile, &st) == nil && st.ID == last.ID
	working := requested && (!answered || st.State == StateRunning) && !c.stale(st, answered)
	if working && !p.matches(last) {
		return Progress{}, ErrBusy
	}
	switch {
	case !requested || !p.matches(last):
		return c.submit(p, false)
	case working:
		if !answered {
			return Progress{Step: "start"}, nil
		}
		return Progress{Step: st.Step}, nil
	case answered && st.State == StateDone:
		// Without the vault key nothing can be decided: that is no lost answer.
		identity, err := secrets.ReadIdentity(filepath.Join(c.VaultDir, "identity.txt"))
		if err != nil {
			return Progress{}, errors.New("vault key unavailable")
		}
		keys, ok := c.open(last, identity)
		if !ok {
			// Lost answer: nobody holds these keys, so the user is replaced.
			return c.submit(p, true)
		}
		defer keys.Clear()
		if refs, err = rustfsiam.StoreSourceKeys(ctx, store, caller, p.SourceID, p.RepositoryID, keys); err != nil {
			return Progress{}, err
		}
		if err = os.Remove(filepath.Join(c.Dir, answerFile)); err != nil {
			return Progress{}, errors.New("used answer not removed")
		}
		return Progress{Done: true, Step: "done", Result: c.result(p, refs)}, nil
	case answered && st.State == StateFailed && st.Code == codeUserExists && !last.Replace:
		// The vault has no complete pair, so the keys of that user are lost.
		return c.submit(p, true)
	case !answered || st.State == StateRunning || retry:
		return c.submit(p, last.Replace)
	}
	return Progress{Failed: true, Step: st.Step, Reason: st.Error}, nil
}

// stale reports whether the helper had enough time for the last request.
func (c *Client) stale(st status, answered bool) bool {
	at := st.At
	if !answered {
		info, err := os.Lstat(filepath.Join(c.Dir, requestFile))
		if err != nil {
			return true
		}
		at = info.ModTime()
	}
	age := c.now().Sub(at)
	return age > staleAfter || age < -staleAfter
}

func (c *Client) submit(p Plan, replace bool) (Progress, error) {
	recipient, err := secrets.ReadRecipient(filepath.Join(c.VaultDir, "recipient.txt"))
	if err != nil {
		return Progress{}, errors.New("vault recipient unavailable")
	}
	id, err := newID()
	if err != nil {
		return Progress{}, err
	}
	r := request{Format: format, ID: id, SourceID: p.SourceID, RepositoryID: p.RepositoryID, RetentionDays: p.RetentionDays, QuotaBytes: p.QuotaBytes, Recipient: recipient, Replace: replace}
	if writeJSON(c.Dir, requestFile, r, 0o600) != nil {
		return Progress{}, errors.New("request not written")
	}
	return Progress{Step: "start"}, nil
}

// open decrypts the answer and accepts it only for exactly this request.
func (c *Client) open(r request, identity string) (rustfsiam.SourceKeys, bool) {
	sealed, err := readFile(c.Dir, answerFile)
	if err != nil {
		return rustfsiam.SourceKeys{}, false
	}
	plain, err := secrets.Unseal(sealed, identity)
	defer clear(plain)
	var a answer
	if err != nil || strictjson.Decode(plain, &a) != nil {
		return rustfsiam.SourceKeys{}, false
	}
	keys := rustfsiam.SourceKeys{Access: a.AccessKey, Secret: a.SecretKey}
	if a.Format != format || a.ID != r.ID || a.SourceID != r.SourceID || a.RepositoryID != r.RepositoryID || a.Endpoint != c.Endpoint ||
		a.Bucket != rustfsiam.SourceBucket(r.SourceID) || a.RetentionDays != r.RetentionDays || a.QuotaBytes != r.QuotaBytes || !rustfsiam.ValidSourceKeys(r.SourceID, keys) {
		keys.Clear()
		return rustfsiam.SourceKeys{}, false
	}
	return keys, true
}

func (c *Client) result(p Plan, refs rustfsiam.KeyReferences) rustfsiam.Result {
	return rustfsiam.Result{SourceID: p.SourceID, RepositoryID: p.RepositoryID, Policy: rustfsiam.PolicyName(p.SourceID), Endpoint: c.Endpoint,
		Bucket: rustfsiam.SourceBucket(p.SourceID), AccessKey: refs.Access, SecretKey: refs.Secret,
		ObjectLock: restic.S3ObjectLockContract{Mode: "COMPLIANCE", Days: p.RetentionDays}}
}
