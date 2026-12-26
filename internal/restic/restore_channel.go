package restic

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"ur-backupos/internal/objectrepo"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/sourceexec"
)

// restoreChannel is the repository role of one network restore: a private
// directory with one Unix socket onto the read profile of exactly the bound
// repository, and the empty lock directory the restore view expects. The
// restore process gets no S3 credential, no endpoint and no network.
type restoreChannel struct {
	directory  string
	repository *objectrepo.Repository
	cancel     context.CancelFunc
	done       chan struct{}
}

// openRestoreChannel requires the adapter's single active execution and its
// held process lock: a directory left behind by a crash has no other owner.
func openRestoreChannel(ctx context.Context, runtimeDirectory string, b Binding, creds *s3Credentials) (*restoreChannel, error) {
	if !s3Repository(b) || creds == nil {
		return nil, ErrUnavailable
	}
	repository, err := objectrepo.Open(objectrepo.Config{Endpoint: b.Endpoint, CACertPath: b.CACertPath, Bucket: b.Bucket, Prefix: b.Prefix, Access: creds.AccessKey, Secret: creds.SecretKey})
	if err != nil {
		return nil, ErrUnavailable
	}
	c := &restoreChannel{directory: filepath.Join(runtimeDirectory, "tmp", "restore-channel"), repository: repository}
	listener, err := c.listen()
	if err != nil {
		repository.Close()
		os.RemoveAll(c.directory)
		return nil, ErrUnavailable
	}
	serving, cancel := context.WithCancel(ctx)
	c.cancel, c.done = cancel, make(chan struct{})
	go func() {
		defer close(c.done)
		_ = repository.Serve(serving, listener, objectrepo.Restore)
	}()
	return c, nil
}

func (c *restoreChannel) listen() (net.Listener, error) {
	if os.RemoveAll(c.directory) != nil || os.Mkdir(c.directory, 0o700) != nil || os.Mkdir(filepath.Join(c.directory, "locks"), 0o700) != nil {
		return nil, ErrUnavailable
	}
	held, err := os.Open(c.directory)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer held.Close()
	// Addressing the held directory keeps the name below the socket path limit.
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: fmt.Sprintf("/proc/self/fd/%d/%s", held.Fd(), sourceexec.RestoreChannelName)})
	if err != nil {
		return nil, ErrUnavailable
	}
	// close removes the whole private directory; the descriptor is gone then.
	listener.SetUnlinkOnClose(false)
	socket := filepath.Join(c.directory, sourceexec.RestoreChannelName)
	if os.Chmod(socket, 0o600) != nil {
		listener.Close()
		return nil, ErrUnavailable
	}
	info, err := os.Lstat(socket)
	if err != nil || info.Mode()&os.ModeSocket == 0 || !privatefs.PrivateOwned(info) {
		listener.Close()
		return nil, ErrUnavailable
	}
	return listener, nil
}

func (c *restoreChannel) close() {
	c.cancel()
	c.repository.Close()
	<-c.done
	os.RemoveAll(c.directory)
}
