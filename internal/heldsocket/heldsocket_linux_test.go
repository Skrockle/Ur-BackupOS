package heldsocket

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// manager plays systemd's side of the notify socket.
func manager(t *testing.T) (string, <-chan *os.File, <-chan string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "notify")
	conn, err := net.ListenUnixgram("unixgram", &net.UnixAddr{Name: path, Net: "unixgram"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	files, messages := make(chan *os.File, 8), make(chan string, 8)
	go func() {
		for {
			data, oob := make([]byte, 512), make([]byte, 512)
			n, m, _, _, err := conn.ReadMsgUnix(data, oob)
			if err != nil {
				return
			}
			var fds []int
			if parsed, err := unix.ParseSocketControlMessage(oob[:m]); err == nil && len(parsed) == 1 {
				fds, _ = unix.ParseUnixRights(&parsed[0])
			}
			for _, fd := range fds {
				if strings.HasPrefix(string(data[:n]), "FDSTORE=1") {
					files <- os.NewFile(uintptr(fd), "held")
				} else {
					unix.Close(fd)
				}
			}
			messages <- string(data[:n])
		}
	}()
	return path, files, messages
}

// The next process, started with the held socket, answers a connection made
// while nobody was listening.
func TestConnectionWaitsForTheNextStart(t *testing.T) {
	if address := os.Getenv("HELD_SOCKET_NEXT"); address != "" {
		os.Setenv("LISTEN_PID", fmt.Sprint(os.Getpid()))
		s := Receive()
		if os.Getenv("LISTEN_FDS") != "" || os.Getenv("NOTIFY_SOCKET") != "" {
			t.Fatal("visible to children")
		}
		l, err := s.Listen("web", address)
		if err != nil {
			t.Fatal(err)
		}
		c, err := l.Accept()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(c, "answered\n")
		c.Close()
		return
	}
	path, files, messages := manager(t)
	s := &Sockets{notify: path}
	first, err := s.Listen("web", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := first.Addr().String()
	first.Close()
	if m := <-messages; m != "FDSTORE=1\nFDNAME=web" {
		t.Fatal(m)
	}
	c, err := net.DialTimeout("tcp", address, 5*time.Second)
	if err != nil {
		t.Fatal("refused between two starts", err)
	}
	defer c.Close()
	held := <-files
	next := exec.Command(os.Args[0], "-test.run=^TestConnectionWaitsForTheNextStart$")
	next.Env = append(os.Environ(), "HELD_SOCKET_NEXT="+address, "LISTEN_FDS=1", "LISTEN_FDNAMES=web")
	next.ExtraFiles = []*os.File{held}
	if out, err := next.CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	held.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	if line, err := bufio.NewReader(c).ReadString('\n'); err != nil || line != "answered\n" {
		t.Fatal(line, err)
	}
}

// After a change of address the old socket must not stay open.
func TestSocketOfAnotherAddressIsDropped(t *testing.T) {
	path, _, messages := manager(t)
	old, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f, err := old.(*net.TCPListener).File()
	if err != nil {
		t.Fatal(err)
	}
	address := old.Addr().String()
	old.Close()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	wanted := free.Addr().String()
	free.Close()
	s := &Sockets{notify: path, held: map[string][]*os.File{"web": {f}}}
	l, err := s.Listen("web", wanted)
	if err != nil || l.Addr().String() != wanted {
		t.Fatal(l, err)
	}
	defer l.Close()
	if m := <-messages; m != "FDSTOREREMOVE=1\nFDNAME=web" {
		t.Fatal(m)
	}
	if m := <-messages; m != "FDSTORE=1\nFDNAME=web" {
		t.Fatal(m)
	}
	if c, err := net.Dial("tcp", address); err == nil {
		c.Close()
		t.Fatal("old address still answers")
	}
}

func TestWithoutSystemdNothingChanges(t *testing.T) {
	for _, s := range []*Sockets{nil, {}} {
		l, err := s.Listen("web", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		l.Close()
	}
}

// Passing the socket on must leave it non-blocking: else Accept sits in the
// kernel, and Close and with it the end of the service wait for a connection.
func TestStopDoesNotWaitForAConnection(t *testing.T) {
	path, _, _ := manager(t)
	for _, s := range []*Sockets{{}, {notify: path}} {
		l, err := s.Listen("web", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		done := make(chan struct{})
		go func() {
			_, _ = l.Accept()
			close(done)
		}()
		time.Sleep(100 * time.Millisecond)
		go l.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Fatal("Accept outlives Close")
		}
	}
}

// A server that starts again in this same process gets its socket back, and a
// connection made in between waits for it.
func TestConnectionWaitsForTheNextServerOfThisProcess(t *testing.T) {
	path, files, _ := manager(t)
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := free.Addr().String()
	free.Close()
	s := &Sockets{notify: path}
	first, err := s.Listen("web", address)
	if err != nil {
		t.Fatal(err)
	}
	held := <-files // systemd's copy stays open throughout
	defer held.Close()
	for range 3 {
		first.Close()
		c, err := net.DialTimeout("tcp", address, 5*time.Second)
		if err != nil {
			t.Fatal("refused between two servers", err)
		}
		if first, err = s.Listen("web", address); err != nil {
			t.Fatal(err)
		}
		accepted, err := first.Accept()
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(accepted, "answered\n")
		accepted.Close()
		_ = c.SetDeadline(time.Now().Add(5 * time.Second))
		if line, err := bufio.NewReader(c).ReadString('\n'); err != nil || line != "answered\n" {
			t.Fatal(line, err)
		}
		c.Close()
	}
	first.Close()
}
