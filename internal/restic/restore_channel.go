package restic

import (
	"context"
	"io"
	"os"
	"path/filepath"

	"ur-backupos/internal/objectrepo"
	"ur-backupos/internal/repochannel"
	"ur-backupos/internal/state"
)

// restoreChannel is the repository role of one network restore: a private
// directory with the read profile of exactly the bound repository and the
// empty lock directory the restore view expects.
type restoreChannel struct {
	directory  string
	repository *objectrepo.Repository
	channel    *repochannel.Channel
}

func openObjectRepository(b Binding, creds *s3Credentials) (*objectrepo.Repository, error) {
	if !s3Repository(b) || creds == nil {
		return nil, ErrUnavailable
	}
	repository, err := objectrepo.Open(objectrepo.Config{Endpoint: b.Endpoint, CACertPath: b.CACertPath, Bucket: b.Bucket, Prefix: b.Prefix, Access: creds.AccessKey, Secret: creds.SecretKey})
	if err != nil {
		return nil, ErrUnavailable
	}
	return repository, nil
}

// openRestoreChannel requires the adapter's single active execution and its
// held process lock: a directory left behind by a crash has no other owner.
func openRestoreChannel(runtimeDirectory string, b Binding, creds *s3Credentials) (*restoreChannel, error) {
	repository, err := openObjectRepository(b, creds)
	if err != nil {
		return nil, err
	}
	c := &restoreChannel{directory: filepath.Join(runtimeDirectory, "tmp", "restore-channel"), repository: repository}
	if os.RemoveAll(c.directory) == nil && os.Mkdir(c.directory, 0o700) == nil && os.Mkdir(filepath.Join(c.directory, "locks"), 0o700) == nil {
		c.channel, err = repochannel.Open(c.directory, repository.Handler(objectrepo.Restore))
	}
	if err != nil || c.channel == nil {
		repository.Close()
		os.RemoveAll(c.directory)
		return nil, ErrUnavailable
	}
	return c, nil
}

func (c *restoreChannel) close() {
	c.repository.Close()
	c.channel.Close()
	os.RemoveAll(c.directory)
}

// OpenAgentRepository opens the S3 repository behind one agent binding with
// the owner's credentials. The caller serves it only to the bound agent and
// closes it; the credentials never leave this process.
func OpenAgentRepository(ctx context.Context, store *state.Store, vaultIdentity string, b Binding) (*objectrepo.Repository, error) {
	if store == nil || !validS3Binding(b) {
		return nil, ErrUnavailable
	}
	creds, err := readS3Credentials(b, func(ref state.VaultReference, consume func(io.Reader) error) error {
		return store.UseOwnerSecret(ctx, ref, vaultIdentity, consume)
	})
	if err != nil {
		return nil, ErrIdentity
	}
	defer clear(creds.AccessKey)
	defer clear(creds.SecretKey)
	return openObjectRepository(b, creds)
}
