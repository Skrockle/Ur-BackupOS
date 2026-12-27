package server

import (
	"net"
	"sync"
	"time"
)

// net/http drops a request that arrives on an accepted connection after
// Shutdown began. So accepting ends first: whoever connects from then on waits
// for the next start, and whoever is already in gets an answer.
const drainTime = 300 * time.Millisecond

type pausedListener struct {
	net.Listener
	paused, closed       chan struct{}
	pauseOnce, closeOnce sync.Once
	closeErr             error
}

func pausable(l net.Listener) *pausedListener {
	return &pausedListener{Listener: l, paused: make(chan struct{}), closed: make(chan struct{})}
}

// Accept fails only after Close, so that the server keeps answering meanwhile.
func (l *pausedListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err != nil {
		select {
		case <-l.paused:
			<-l.closed
		default:
		}
	}
	return c, err
}

func (l *pausedListener) pause() {
	l.pauseOnce.Do(func() {
		close(l.paused)
		l.closeErr = l.Listener.Close()
	})
}

func (l *pausedListener) Close() error {
	l.pause()
	l.closeOnce.Do(func() { close(l.closed) })
	return l.closeErr
}
