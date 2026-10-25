package updates

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"ur-backupos/internal/strictjson"
)

// The journal makes the previous/current transition one recoverable transaction
// under the installation lock. The single current symlink remains the commit.
type activation struct {
	Current  string `json:"current"`
	Previous string `json:"previous"`
	Next     string `json:"next"`
}

func (i *installation) activate(next string) error {
	current, err := i.pointer("current")
	if err != nil {
		return err
	}
	previous, err := i.pointer("previous")
	if err != nil {
		return err
	}
	if !releasePathPattern.MatchString(next) || next == current {
		return errors.New("invalid activation transaction")
	}
	if current == "" && previous != "" {
		return errors.New("previous release without current release")
	}
	journal, err := json.Marshal(activation{current, previous, next})
	if err != nil {
		return err
	}
	if err = i.writeNew("activation.json", journal, 0600); err != nil {
		return err
	}
	if err = syncDir(i.path); err != nil {
		return err
	}
	var changeErr error
	if current != "" {
		changeErr = i.replaceLink("previous", current)
	}
	if changeErr == nil {
		changeErr = i.replaceLink("current", next)
	}
	// Reconcile even a failed rename/flush: do not lose the old previous pointer
	// if the current-pointer commit never happened. A process ending here is
	// reconciled by openInstallation before any subsequent sync or rollback.
	return errors.Join(changeErr, i.recoverActivation())
}

func (i *installation) recoverActivation() error {
	if _, err := i.root.Lstat("activation.json"); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return errors.New("inspect interrupted activation")
	}
	data, err := ReadLocal(filepath.Join(i.path, "activation.json"), 4096, true)
	if err != nil {
		return err
	}
	var journal activation
	if strictjson.Decode(data, &journal) != nil || !releasePathPattern.MatchString(journal.Next) || journal.Next == journal.Current ||
		(journal.Current != "" && !releasePathPattern.MatchString(journal.Current)) ||
		(journal.Previous != "" && !releasePathPattern.MatchString(journal.Previous)) ||
		(journal.Current == "" && journal.Previous != "") {
		return errors.New("invalid interrupted activation journal")
	}
	current, err := i.pointer("current")
	if err != nil {
		return err
	}
	var expectedPrevious string
	switch current {
	case journal.Current:
		expectedPrevious = journal.Previous
	case journal.Next:
		expectedPrevious = journal.Current
	default:
		return errors.New("unknown activation outcome; preserve journal for reconciliation")
	}
	previous, err := i.pointer("previous")
	if err != nil {
		return err
	}
	if previous != expectedPrevious {
		if expectedPrevious == "" {
			if err = i.root.Remove("previous"); err != nil {
				return errors.New("restore initial activation state")
			}
		} else if err = i.replaceLink("previous", expectedPrevious); err != nil {
			return err
		}
	}
	if err = i.root.Remove("activation.json"); err != nil {
		return errors.New("finish activation reconciliation")
	}
	return syncDir(i.path)
}
