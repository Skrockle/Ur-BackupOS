package sysupdate

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestNamesAndNumbers(t *testing.T) {
	for _, c := range []struct {
		name   string
		number int64
		want   bool
	}{
		{"0.9.1", 2, true}, {"0.9.2", 20000, true}, {"0.9.3-dev.1", 20001, true}, {"1.0-dev.9999", 29999, true},
		{"0.9.2", 20001, false}, {"0.9.3-dev.1", 20002, false}, {"0.9.3-dev.1", 20000, false}, {"0.9.3-dev.1", 1, false},
		{"0.9.3-dev.0", 20000, false}, {"0.9.3-dev.01", 20001, false}, {"0.9.3-dev.10000", 30000, false}, {"0.9.3-dev", 20001, false},
		{"0.9.3-rc.1", 20001, false}, {"0.9.3-dev.1-dev.1", 20001, false}, {"0.9.1", 0, false},
	} {
		if got := numbered(c.name, c.number); got != c.want {
			t.Error(c.name, c.number, got)
		}
	}
	name, number, err := DevBuild("0.9.3", 30000, 7)
	if err != nil || name != "0.9.3-dev.7" || number != 20007 || Tag(name) != "appliance-0.9.3-dev.7" || Tag("0.9.3") != "v0.9.3" {
		t.Fatal(name, number, err)
	}
	for _, bad := range []struct {
		next   string
		number int64
		n      int
	}{{"0.9.1", 2, 1}, {"0.9.3", 30000, 0}, {"0.9.3", 30000, 10000}, {"0.9.3-dev.1", 20001, 1}, {"0.9.3", 30001, 1}, {"0.9.3", 10000, 1}} {
		if name, _, err := DevBuild(bad.next, bad.number, bad.n); err == nil {
			t.Error("accepted", bad, name)
		}
	}
}

// Installed stable < its successor's builds < successor, and the way back.
func TestFollows(t *testing.T) {
	for _, c := range []struct {
		have, next  int64
		stable, dev bool
	}{
		{2, 20000, true, true}, {20000, 20001, false, true}, {20001, 20002, false, true}, {20002, 30000, true, true},
		{20002, 20001, false, false}, {20002, 20002, false, false}, {30000, 20002, false, false}, {30000, 20000, false, false},
		{20002, 20000, true, false}, {20002, 10000, false, false}, {20002, 2, false, false}, {20000, 20000, false, false},
	} {
		if got := Follows(c.have, c.next, Stable); got != c.stable || Follows(c.have, c.next, "") != got {
			t.Error("stable", c, got)
		}
		if got := Follows(c.have, c.next, Dev); got != c.dev {
			t.Error("dev", c, got)
		}
	}
}

func TestEachKeySignsItsChannelOnly(t *testing.T) {
	stable, dev, other := trust(t), trust(t), trust(t)
	pack := func(name string, number int64, by Trust) []byte {
		t.Helper()
		r := release()
		r.Name, r.Version = name, number
		var out bytes.Buffer
		if err := Build(&out, [][]byte{by.Root}, by.ReleaseKey, r, bytes.NewReader(slot), now); err != nil {
			t.Fatal(err)
		}
		return out.Bytes()
	}
	one := []Trusted{{Stable, stable.Root}}
	both := append(one, Trusted{Dev, dev.Root})
	for name, c := range map[string]struct {
		data []byte
		with []Trusted
		want error
	}{
		"stable on stable":           {pack("0.9.3", 30000, stable), one, nil},
		"stable on dev":              {pack("0.9.3", 30000, stable), both, nil},
		"dev on dev":                 {pack("0.9.3-dev.1", 20001, dev), both, nil},
		"dev on stable":              {pack("0.9.3-dev.1", 20001, dev), one, ErrSignature},
		"stable signed as dev":       {pack("0.9.3", 30000, dev), both, ErrChannel},
		"dev signed as stable":       {pack("0.9.3-dev.1", 20001, stable), both, ErrChannel},
		"dev signed as stable, else": {pack("0.9.3-dev.1", 20001, stable), one, ErrChannel},
		"foreign":                    {pack("0.9.3-dev.1", 20001, other), both, ErrSignature},
		"no root":                    {pack("0.9.3", 30000, stable), nil, ErrNoTrust},
	} {
		p, err := OpenChannel(bytes.NewReader(c.data), c.with, now)
		if !errors.Is(err, c.want) || err == nil && (p.Channel != ChannelOf(p.Release.Name) || p.Finish() != nil) {
			t.Error(name, err)
		}
	}
	if _, err := OpenChannel(bytes.NewReader(pack("0.9.3-dev.1", 20001, dev)), both, now.Add(2*packageLifetime)); !errors.Is(err, ErrExpired) {
		t.Error("expired", err)
	}
	next, err := ReplaceReleaseKey(stable.Root, stable.RootKey, now)
	if err != nil || !SameRoot(stable.Root, next.Root) || SameRoot(stable.Root, dev.Root) {
		t.Error("roots", err)
	}
	r := release()
	r.Name, r.Version = "0.9.3-dev.1", 5
	if Build(io.Discard, [][]byte{dev.Root}, dev.ReleaseKey, r, bytes.NewReader(slot), now) == nil {
		t.Error("signed a number of the other channel")
	}
}

func TestAcceptByChannel(t *testing.T) {
	r := release()
	have := Installed{Version: 20005, StateSchema: 23, Restic: r.Restic, RustFS: r.RustFS}
	accept := func(name string, number int64, channel string, schema int) error {
		r.Name, r.Version, r.StateSchema, have.Channel = name, number, schema, channel
		return r.Accept(have)
	}
	for _, c := range []struct {
		name    string
		number  int64
		channel string
		schema  int
		want    error
	}{
		{"0.9.3-dev.6", 20006, Dev, 23, nil},
		{"0.9.3-dev.6", 20006, Stable, 23, ErrChannel},
		{"0.9.3-dev.6", 20006, "", 23, ErrChannel},
		{"0.9.3", 30000, Dev, 23, nil},
		{"0.9.3", 30000, Stable, 24, nil},
		{"0.9.2", 20000, Stable, 23, nil},
		{"0.9.2", 20000, Stable, 22, ErrSchema}, // the way back is closed, and says why
		{"0.9.2", 20000, Dev, 23, ErrNotNewer},
		{"0.9.1", 3, Stable, 23, ErrNotNewer},
		{"0.9.3-dev.4", 20004, Dev, 23, ErrNotNewer},
	} {
		if err := accept(c.name, c.number, c.channel, c.schema); !errors.Is(err, c.want) {
			t.Error(c, err)
		}
	}
}

func TestStableNeverBuildsOnDev(t *testing.T) {
	r := release()
	d := strings.Repeat("ab", 32)
	base := func(name string, number int64) *Base {
		return &Base{Version: number, Name: name, Commit: strings.Repeat("c", 40), Manifest: d}
	}
	r.Name, r.Version, r.Base = "0.9.3", 30000, base("0.9.3-dev.1", 20001)
	if r.valid() {
		t.Error("stable on dev")
	}
	r.Base = base("0.9.2", 20000)
	if !r.valid() {
		t.Error("stable on stable")
	}
	r.Name, r.Version = "0.9.3-dev.2", 20002
	if !r.valid() {
		t.Error("dev on stable")
	}
	r.Base = base("0.9.3-dev.1", 20001)
	if !r.valid() {
		t.Error("dev on dev")
	}
	list, err := Split(strings.NewReader("abc"), r, 2, func(string) (io.WriteCloser, error) { return discard{}, nil })
	if err != nil || list.Parts[1].Name != "ur-backupos-0.9.3-dev.2-from-0.9.3-dev.1.ubos.02" {
		t.Error(list, err)
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }
func (discard) Close() error                { return nil }
