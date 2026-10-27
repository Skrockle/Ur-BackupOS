// Package netguard shares the native connection budget across management services.
package netguard

import (
	"net"
	"sync"
)

type Listener struct {
	net.Listener
	Slots chan struct{}
}

func (l *Listener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		select {
		case l.Slots <- struct{}{}:
			return &Conn{Conn: conn, Release: func() { <-l.Slots }}, nil
		default:
			_ = conn.Close()
		}
	}
}

type Conn struct {
	net.Conn
	once    sync.Once
	Release func()
}

func (c *Conn) Close() error { err := c.Conn.Close(); c.once.Do(c.Release); return err }
