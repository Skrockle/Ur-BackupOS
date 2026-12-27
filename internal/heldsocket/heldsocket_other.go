//go:build !linux

// Package heldsocket lets systemd hold listening sockets; elsewhere it opens
// new ones.
package heldsocket

import "net"

type Sockets struct{}

func Receive() *Sockets { return &Sockets{} }

func (*Sockets) Listen(_, address string) (net.Listener, error) { return net.Listen("tcp", address) }
