// Package repochannel offers one repository to one isolated native process: a
// private directory with a single Unix socket instead of repository data. The
// process learns no endpoint, credential or certificate and needs no network.
package repochannel

import (
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/privatefs"
)

var ErrUnavailable = errors.New("repository channel unavailable")

// Name is the fixed socket name inside the repository role directory.
const Name = "native.sock"

// Address is the native repository address of the channel in a directory.
func Address(directory string) string { return "rest:http+unix://" + directory + "/" + Name + ":/" }

// Channel serves one handler until Close.
type Channel struct {
	socket string
	server *http.Server
	done   chan struct{}
}

// Open serves handler inside an existing private directory. Besides the
// socket of an ended owner the directory may only contain an empty lock
// directory: real repository data is never hidden behind a channel. The
// caller guarantees that no other owner of this directory is running.
func Open(directory string, handler http.Handler) (*Channel, error) {
	if handler == nil || !filepath.IsAbs(directory) {
		return nil, ErrUnavailable
	}
	info, err := os.Lstat(directory)
	if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) {
		return nil, ErrUnavailable
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, ErrUnavailable
	}
	socket := filepath.Join(directory, Name)
	for _, entry := range entries {
		switch {
		case entry.Name() == "locks" && entry.IsDir():
			if locks, err := os.ReadDir(filepath.Join(directory, "locks")); err != nil || len(locks) != 0 {
				return nil, ErrUnavailable
			}
		case entry.Name() == Name && entry.Type() == os.ModeSocket:
			if os.Remove(socket) != nil {
				return nil, ErrUnavailable
			}
		default:
			return nil, ErrUnavailable
		}
	}
	held, err := os.Open(directory)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer held.Close()
	// Addressing the held directory keeps the name below the socket path limit.
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: fmt.Sprintf("/proc/self/fd/%d/%s", held.Fd(), Name)})
	if err != nil {
		return nil, ErrUnavailable
	}
	// The listening address dies with the held descriptor; Close removes the
	// socket by its real path instead.
	listener.SetUnlinkOnClose(false)
	err = os.Chmod(socket, 0o600)
	if err == nil {
		info, err = os.Lstat(socket)
	}
	if err != nil || info.Mode()&os.ModeSocket == 0 || !privatefs.PrivateOwned(info) {
		listener.Close()
		os.Remove(socket)
		return nil, ErrUnavailable
	}
	c := &Channel{socket: socket, done: make(chan struct{}), server: &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 8 << 10, ErrorLog: log.New(io.Discard, "", 0)}}
	go func() {
		defer close(c.done)
		_ = c.server.Serve(listener)
	}()
	return c, nil
}

// Close ends every connection and removes the socket.
func (c *Channel) Close() error {
	err := c.server.Close()
	<-c.done
	if removeErr := os.Remove(c.socket); removeErr != nil && !os.IsNotExist(removeErr) {
		return ErrUnavailable
	}
	return err
}
