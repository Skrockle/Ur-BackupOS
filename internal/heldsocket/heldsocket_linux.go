// Package heldsocket lets systemd hold listening sockets while the service
// starts again. Connections made in the meantime wait instead of failing
// (docs/architecture/2026-12-27-restart-without-gap.md).
package heldsocket

import (
	"errors"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
)

const (
	firstDescriptor = 3
	maxDescriptors  = 16
)

// Sockets are the ones handed over at the start.
type Sockets struct {
	notify string
	mu     sync.Mutex
	held   map[string][]*os.File
}

// Receive takes over what systemd passed to this process and removes it from
// the environment, so that no child sees it. Without systemd it holds nothing.
func Receive() *Sockets {
	s := &Sockets{notify: os.Getenv("NOTIFY_SOCKET"), held: map[string][]*os.File{}}
	pid, count, names := os.Getenv("LISTEN_PID"), os.Getenv("LISTEN_FDS"), strings.Split(os.Getenv("LISTEN_FDNAMES"), ":")
	for _, name := range []string{"NOTIFY_SOCKET", "LISTEN_PID", "LISTEN_PIDFDID", "LISTEN_FDS", "LISTEN_FDNAMES"} {
		_ = os.Unsetenv(name)
	}
	n, err := strconv.Atoi(count)
	if pid != strconv.Itoa(os.Getpid()) || err != nil || n < 1 || n > maxDescriptors {
		return s
	}
	for i := range n {
		fd := firstDescriptor + i
		unix.CloseOnExec(fd)
		name := ""
		if len(names) == n {
			name = names[i]
		}
		s.held[name] = append(s.held[name], os.NewFile(uintptr(fd), name))
	}
	return s
}

// Listen returns the held socket of that name if it listens on exactly this
// address, else a new one, which systemd then holds for the next start. If
// systemd does not take it, the next start opens a new one again.
func (s *Sockets) Listen(name, address string) (net.Listener, error) {
	if s == nil {
		return net.Listen("tcp", address)
	}
	s.mu.Lock()
	files := s.held[name]
	delete(s.held, name)
	s.mu.Unlock()
	var found net.Listener
	for _, f := range files {
		l, err := net.FileListener(f)
		_ = f.Close()
		if err != nil {
			continue
		}
		if len(files) == 1 && same(l.Addr(), address) {
			found = l
			continue
		}
		_ = l.Close()
	}
	if found != nil {
		s.keep(name, found)
		return found, nil
	}
	if len(files) != 0 {
		// systemd's copy goes too: it would keep the old address occupied.
		_ = s.send("FDSTOREREMOVE=1\nFDNAME="+name, -1)
	}
	l, err := listen(address, len(files) != 0)
	if err != nil {
		return nil, err
	}
	if tcp, ok := l.(*net.TCPListener); ok {
		// Not File().Fd(): that makes the socket itself blocking.
		if raw, err := tcp.SyscallConn(); err == nil {
			_ = raw.Control(func(fd uintptr) { _ = s.send("FDSTORE=1\nFDNAME="+name, int(fd)) })
		}
	}
	s.keep(name, l)
	return l, nil
}

// keep holds a copy in this process too, for a server that starts again here.
// Without it the next Listen would find the address occupied by systemd's copy.
func (s *Sockets) keep(name string, l net.Listener) {
	tcp, ok := l.(*net.TCPListener)
	if !ok {
		return
	}
	raw, err := tcp.SyscallConn()
	if err != nil {
		return
	}
	copied := -1
	if raw.Control(func(fd uintptr) { copied, err = unix.FcntlInt(fd, unix.F_DUPFD_CLOEXEC, 0) }) != nil || err != nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held == nil {
		s.held = map[string][]*os.File{}
	}
	s.held[name] = []*os.File{os.NewFile(uintptr(copied), name)}
}

// listen waits a moment for systemd to let go of the old socket.
func listen(address string, dropped bool) (net.Listener, error) {
	for try := 0; ; try++ {
		l, err := net.Listen("tcp", address)
		if err == nil || !dropped || try == 20 || !errors.Is(err, unix.EADDRINUSE) {
			return l, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func same(have net.Addr, want string) bool {
	tcp, ok := have.(*net.TCPAddr)
	address, err := netip.ParseAddrPort(want)
	if !ok || err != nil || address.Port() == 0 {
		return false
	}
	got := tcp.AddrPort()
	return got.Port() == address.Port() && got.Addr().Unmap() == address.Addr().Unmap()
}

func (s *Sockets) send(message string, fd int) error {
	if s.notify == "" {
		return nil
	}
	name := s.notify
	if name[0] == '@' {
		name = "\x00" + name[1:]
	}
	socket, err := unix.Socket(unix.AF_UNIX, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		return err
	}
	defer unix.Close(socket)
	if err = unix.SetsockoptTimeval(socket, unix.SOL_SOCKET, unix.SO_SNDTIMEO, &unix.Timeval{Sec: 2}); err != nil {
		return err
	}
	var rights []byte
	if fd >= 0 {
		rights = unix.UnixRights(fd)
	}
	return unix.Sendmsg(socket, []byte(message), rights, &unix.SockaddrUnix{Name: name}, unix.MSG_NOSIGNAL)
}
