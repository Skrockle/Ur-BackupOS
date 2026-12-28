package mdns

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

type packet struct {
	data []byte
	from netip.AddrPort
	to   netip.AddrPort
}

// wire is one end of a network segment.
type wire struct {
	mu   sync.Mutex
	in   chan packet
	sent chan packet
	stop chan struct{}
}

func newWire() *wire {
	return &wire{in: make(chan packet, 16), sent: make(chan packet, 64), stop: make(chan struct{})}
}

func (w *wire) SetReadDeadline(at time.Time) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	stop := make(chan struct{})
	old := w.stop
	w.stop = stop
	if !at.IsZero() {
		time.AfterFunc(time.Until(at), func() { close(stop) })
	}
	_ = old
	return nil
}

func (w *wire) ReadFromUDPAddrPort(b []byte) (int, netip.AddrPort, error) {
	for {
		w.mu.Lock()
		stop := w.stop
		w.mu.Unlock()
		select {
		case p := <-w.in:
			return copy(b, p.data), p.from, nil
		case <-stop:
			return 0, netip.AddrPort{}, os.ErrDeadlineExceeded
		case <-time.After(10 * time.Millisecond): // the deadline may have changed
		}
	}
}

func (w *wire) WriteToUDPAddrPort(b []byte, to netip.AddrPort) (int, error) {
	w.sent <- packet{data: append([]byte(nil), b...), to: to}
	return len(b), nil
}

var home = netip.MustParsePrefix("192.168.1.20/24")

func neighbour(port uint16) netip.AddrPort {
	return netip.AddrPortFrom(netip.MustParseAddr("192.168.1.9"), port)
}

func ask(t *testing.T, name string, kind dnsmessage.Type, class dnsmessage.Class) []byte {
	t.Helper()
	b := dnsmessage.NewBuilder(nil, dnsmessage.Header{ID: 77})
	data, err := finish(b.StartQuestions(), b.Question(dnsmessage.Question{Name: dnsmessage.MustNewName(name), Type: kind, Class: class}), &b)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func serve(t *testing.T, r *Responder, w *wire) (end func(), result chan error) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	result = make(chan error, 1)
	go func() { result <- r.Serve(ctx, w) }()
	return cancel, result
}

func TestAnswersForItsNameOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r, err := New("Keller-NAS", home)
		if err != nil {
			t.Fatal(err)
		}
		w := newWire()
		end, result := serve(t, r, w)
		time.Sleep(3 * time.Second)
		if len(w.sent) != 5 { // three questions whether the name is free, two announcements
			t.Fatal(len(w.sent))
		}
		var m dnsmessage.Message
		for i := range 5 {
			p := <-w.sent
			if err := m.Unpack(p.data); err != nil || p.to != group || m.Response != (i > 2) {
				t.Fatal(i, err, m)
			}
		}
		if a, ok := m.Answers[0].Body.(*dnsmessage.AResource); !ok || a.A != [4]byte{192, 168, 1, 20} || m.Answers[0].Header.Name.String() != "keller-nas.local." || m.Answers[0].Header.TTL != ttl || m.Answers[0].Header.Class != dnsmessage.ClassINET|cacheOnly || len(m.Additionals) != 1 || m.Additionals[0].Header.Type != typeNSEC {
			t.Fatal(m)
		}

		// A neighbour asks: everybody hears the answer, at most once a second.
		for range 5 {
			w.in <- packet{data: ask(t, "KELLER-nas.local.", dnsmessage.TypeA, dnsmessage.ClassINET|cacheOnly), from: neighbour(port)}
		}
		time.Sleep(500 * time.Millisecond)
		if len(w.sent) != 1 || (<-w.sent).to != group {
			t.Fatal("answer to all")
		}
		// A plain resolver gets its own answer, for IPv6 the hint that there is none.
		time.Sleep(time.Second)
		w.in <- packet{data: ask(t, "keller-nas.local.", dnsmessage.TypeAAAA, dnsmessage.ClassINET), from: neighbour(40000)}
		time.Sleep(time.Second)
		p := <-w.sent
		if err := m.Unpack(p.data); err != nil || p.to != neighbour(40000) || m.ID != 77 || len(m.Questions) != 1 || m.Answers[0].Header.TTL != legacyTTL || m.Answers[0].Header.Class != dnsmessage.ClassINET {
			t.Fatal(err, p.to, m)
		}

		// Nothing for other names, types, networks or broken packets.
		good := ask(t, "keller-nas.local.", dnsmessage.TypeA, dnsmessage.ClassINET)
		for name, p := range map[string]packet{
			"other name":    {data: ask(t, "drucker.local.", dnsmessage.TypeA, dnsmessage.ClassINET), from: neighbour(port)},
			"service":       {data: ask(t, "_http._tcp.local.", dnsmessage.TypePTR, dnsmessage.ClassINET), from: neighbour(port)},
			"other type":    {data: ask(t, "keller-nas.local.", dnsmessage.TypeTXT, dnsmessage.ClassINET), from: neighbour(port)},
			"other network": {data: good, from: netip.MustParseAddrPort("8.8.8.8:5353")},
			"empty":         {from: neighbour(port)},
			"cut":           {data: good[:len(good)-3], from: neighbour(port)},
			"noise":         {data: []byte(strings.Repeat("\xc0\x0c", 400)), from: neighbour(port)},
		} {
			w.in <- p
			time.Sleep(2 * time.Second)
			if len(w.sent) != 0 {
				t.Fatal(name)
			}
		}
		end()
		if err := <-result; !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	})
}

func TestStepsBackFromATakenName(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, late := range []time.Duration{100 * time.Millisecond, 10 * time.Second} {
			r, _ := New("nas", home)
			other, _ := New("nas", netip.MustParsePrefix("192.168.1.9/24"))
			claim, err := other.answer(nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			w := newWire()
			_, result := serve(t, r, w)
			time.Sleep(late)
			own, _ := r.answer(nil, 0) // the same address is no conflict
			w.in <- packet{data: own, from: neighbour(port)}
			w.in <- packet{data: claim, from: neighbour(port)}
			if err := <-result; !errors.Is(err, ErrTaken) {
				t.Fatal(late, err)
			}
		}
	})
}

func TestNames(t *testing.T) {
	for _, bad := range []string{"", "a.b", `a\b`, strings.Repeat("a", 64)} {
		if _, err := New(bad, home); err == nil {
			t.Fatal(bad)
		}
	}
	if _, err := New("nas", netip.MustParsePrefix("fd00::1/64")); err == nil {
		t.Fatal("only IPv4")
	}
}

func FuzzRead(f *testing.F) {
	r, _ := New("nas", home)
	data, _ := r.answer(nil, 0)
	f.Add(data)
	data, _ = r.probe()
	f.Add(data)
	f.Fuzz(func(t *testing.T, data []byte) { r.read(data) })
}
