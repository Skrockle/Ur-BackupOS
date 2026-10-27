package state

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
	"ur-backupos/internal/access"
)

// InviteIdentityFile exports a one-time token to an exclusively created private
// file. Export failure may leave a pending (not trusted) invitation until expiry;
// it never confirms successful delivery or overwrites an existing file.
func (s *Store) InviteIdentityFile(ctx context.Context, p access.Principal, cert access.Certificate, destination string, now time.Time) (result error) {
	destination, err := canonicalDestination(destination)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return errors.New("invitation output must be a new private file")
	}
	original, err := f.Stat()
	if err != nil {
		f.Close()
		return errors.New("invitation output validation failed")
	}
	defer func() {
		closeErr := f.Close()
		if closeErr != nil {
			result = errors.Join(result, errors.New("invitation output close unconfirmed"))
		}
		if result != nil {
			if current, err := os.Lstat(destination); err == nil && os.SameFile(original, current) {
				_ = os.Remove(destination)
			}
		}
	}()
	token, err := s.InviteIdentity(ctx, p, cert, now)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if _, err = f.WriteString(token + "\n"); err != nil {
		return errors.New("invitation export unconfirmed")
	}
	if err = f.Sync(); err != nil {
		return errors.New("invitation flush unconfirmed")
	}
	return syncDirectory(filepath.Dir(destination))
}
