// Package mdns answers one question in the local network: which address has
// <name>.local? It is the smallest useful part of RFC 6762. It keeps nothing
// that others send, and says nothing about services or other names.
package mdns

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

const (
	port = 5353
	// ttl is what RFC 6762 recommends for host names.
	ttl       = 120
	legacyTTL = 10
	cacheOnly = 1 << 15 // cache flush in answers, wish for unicast in questions
	typeNSEC  = dnsmessage.Type(47)
	maxPacket = 9000
	questions = 32
	// Answers to the whole network are at most this frequent.
	answerPause = time.Second
	probePause  = 250 * time.Millisecond
)

var group = netip.AddrPortFrom(netip.AddrFrom4([4]byte{224, 0, 0, 251}), port)

// ErrTaken: another device answers to the name.
var ErrTaken = errors.New("another device has this name")

// Conn is a multicast socket on one interface.
type Conn interface {
	ReadFromUDPAddrPort([]byte) (int, netip.AddrPort, error)
	WriteToUDPAddrPort([]byte, netip.AddrPort) (int, error)
	SetReadDeadline(time.Time) error
}

// Listen opens the socket on one interface.
func Listen(i *net.Interface) (*net.UDPConn, error) {
	return net.ListenMulticastUDP("udp4", i, net.UDPAddrFromAddrPort(group))
}

// Responder is one name with one address in one network.
type Responder struct {
	name    dnsmessage.Name
	address netip.Prefix
}

// New takes the name without its ending.
func New(label string, address netip.Prefix) (*Responder, error) {
	if len(label) < 1 || len(label) > 63 || strings.ContainsAny(label, ".\\") || !address.IsValid() || !address.Addr().Is4() {
		return nil, errors.New("invalid name or address")
	}
	name, err := dnsmessage.NewName(strings.ToLower(label) + ".local.")
	if err != nil {
		return nil, errors.New("invalid name or address")
	}
	return &Responder{name: name, address: address}, nil
}

// Serve asks whether the name is free, announces it and answers until ctx ends
// or another device claims the name.
func (r *Responder) Serve(ctx context.Context, c Conn) error {
	stop := context.AfterFunc(ctx, func() { _ = c.SetReadDeadline(time.Unix(1, 0)) })
	defer stop()
	send := func(packet []byte, err error) error {
		if err == nil {
			_, err = c.WriteToUDPAddrPort(packet, group)
		}
		return err
	}
	buffer := make([]byte, maxPacket)
	for range 3 {
		if err := send(r.probe()); err != nil {
			return err
		}
		if err := r.listen(ctx, c, buffer, time.Now().Add(probePause), nil); err != nil {
			return err
		}
	}
	if err := send(r.answer(nil, 0)); err != nil {
		return err
	}
	if err := r.listen(ctx, c, buffer, time.Now().Add(time.Second), nil); err != nil {
		return err
	}
	if err := send(r.answer(nil, 0)); err != nil {
		return err
	}
	last := time.Time{}
	return r.listen(ctx, c, buffer, time.Time{}, func(q query, from netip.AddrPort) error {
		if from.Port() != port { // a plain resolver, waiting for its own answer
			packet, err := r.answer(&q, legacyTTL)
			if err == nil {
				_, _ = c.WriteToUDPAddrPort(packet, from)
			}
			return nil
		}
		if time.Since(last) < answerPause {
			return nil
		}
		last = time.Now()
		return send(r.answer(nil, 0))
	})
}

type query struct {
	id       uint16
	question dnsmessage.Question
}

// listen reads until the deadline, without one until ctx ends.
func (r *Responder) listen(ctx context.Context, c Conn, buffer []byte, until time.Time, asked func(query, netip.AddrPort) error) error {
	if err := c.SetReadDeadline(until); err != nil {
		return err
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		n, from, err := c.ReadFromUDPAddrPort(buffer)
		if err != nil {
			var timeout net.Error
			if errors.As(err, &timeout) && timeout.Timeout() && ctx.Err() == nil && !until.IsZero() {
				return nil
			}
			return errors.Join(ctx.Err(), err)
		}
		from = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
		// Only neighbours count, also when a router lets something through.
		if !r.address.Contains(from.Addr()) || from.Addr() == r.address.Addr() && from.Port() == port {
			continue
		}
		q, ours, taken := r.read(buffer[:n])
		if taken && from.Port() == port {
			return ErrTaken
		}
		if ours && asked != nil {
			if err = asked(q, from); err != nil {
				return err
			}
		}
	}
}

// read looks for a question about the name, or for an answer that gives it
// another address.
func (r *Responder) read(packet []byte) (q query, ours, taken bool) {
	var p dnsmessage.Parser
	head, err := p.Start(packet)
	if err != nil || head.OpCode != 0 || head.RCode != dnsmessage.RCodeSuccess {
		return q, false, false
	}
	for range questions {
		question, err := p.Question()
		if err != nil {
			break
		}
		if head.Response || !r.is(question.Name) || question.Class&^cacheOnly != dnsmessage.ClassINET {
			continue
		}
		switch question.Type {
		case dnsmessage.TypeA, dnsmessage.TypeAAAA, dnsmessage.TypeALL:
			return query{head.ID, question}, true, false
		}
	}
	if !head.Response || p.SkipAllQuestions() != nil {
		return q, false, false
	}
	for range questions {
		h, err := p.AnswerHeader()
		if err != nil {
			break
		}
		if r.is(h.Name) && h.Type == dnsmessage.TypeA && h.Class&^cacheOnly == dnsmessage.ClassINET && h.TTL != 0 {
			a, err := p.AResource()
			if err != nil {
				break
			}
			if netip.AddrFrom4(a.A) != r.address.Addr() {
				return q, false, true
			}
			continue
		}
		if p.SkipAnswer() != nil {
			break
		}
	}
	return q, false, false
}

func (r *Responder) is(name dnsmessage.Name) bool {
	return strings.EqualFold(name.String(), r.name.String())
}

func (r *Responder) probe() ([]byte, error) {
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{})
	return finish(b.StartQuestions(), b.Question(dnsmessage.Question{Name: r.name, Type: dnsmessage.TypeALL, Class: dnsmessage.ClassINET}), &b)
}

func finish(first, second error, b *dnsmessage.Builder) ([]byte, error) {
	if err := errors.Join(first, second); err != nil {
		return nil, err
	}
	return b.Finish()
}

// answer is the address, and that there is no other kind: a client that also
// asks for IPv6 then does not wait. For a plain resolver it repeats the
// question and its number.
func (r *Responder) answer(q *query, seconds uint32) ([]byte, error) {
	head := dnsmessage.Header{Response: true, Authoritative: true}
	class := dnsmessage.ClassINET | cacheOnly
	if q != nil {
		head.ID, class = q.id, dnsmessage.ClassINET
	} else {
		seconds = ttl
	}
	b := dnsmessage.NewBuilder(nil, head)
	if q != nil {
		q.question.Class = dnsmessage.ClassINET
		if err := errors.Join(b.StartQuestions(), b.Question(q.question)); err != nil {
			return nil, err
		}
	}
	own := dnsmessage.ResourceHeader{Name: r.name, Class: class, TTL: seconds}
	if err := errors.Join(b.StartAnswers(), b.AResource(own, dnsmessage.AResource{A: r.address.Addr().As4()})); err != nil {
		return nil, err
	}
	// NSEC: the name itself, then window 0 with one byte: only type A.
	var data []byte
	for part := range strings.SplitSeq(strings.TrimSuffix(r.name.String(), "."), ".") {
		data = append(append(data, byte(len(part))), part...)
	}
	data = append(data, 0, 0, 1, 0x40)
	own.Type = typeNSEC
	return finish(b.StartAdditionals(), b.UnknownResource(own, dnsmessage.UnknownResource{Type: typeNSEC, Data: data}), &b)
}
