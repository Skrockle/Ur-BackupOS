package sysupdate

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/identifiers"
)

// Two channels with one trust root each. Name and number both tell the channel,
// so a release needs no further field that older systems would refuse.
//
// Stable versions have the numbers 20000, 30000 and so on; those before 0.9.2
// counted from 1. Development builds of the next stable version lie in the gap
// below it: 0.9.3 with the number 30000 is preceded by 0.9.3-dev.1 with 20001.
const (
	Stable = "stable"
	Dev    = "dev"

	numberStep = 10000
	devMark    = "-dev."
)

var namePattern = regexp.MustCompile(`^[0-9]{1,4}(\.[0-9]{1,4}){1,2}(-dev\.[1-9][0-9]{0,3})?$`)

// ErrChannel: a genuine version of a channel that this system does not follow,
// or one signed with the key of the other channel.
var ErrChannel = errors.New("this version belongs to another channel")

// ValidName tells whether name is one of either channel.
func ValidName(name string) bool { return namePattern.MatchString(name) }

// ChannelOf is the channel that a valid name belongs to.
func ChannelOf(name string) string {
	if strings.Contains(name, devMark) {
		return Dev
	}
	return Stable
}

// Tag is where a version is published. Development tags must neither start the
// workflow of the stable channel (v[0-9]*) nor look like the former dev-*.
func Tag(name string) string {
	if ChannelOf(name) == Dev {
		return "appliance-" + name
	}
	return "v" + name
}

// numbered tells whether name and number say the same about the channel.
func numbered(name string, version int64) bool {
	if !namePattern.MatchString(name) || version < 1 {
		return false
	}
	build := version % numberStep
	if _, n, dev := strings.Cut(name, devMark); dev {
		return version > numberStep && strconv.FormatInt(build, 10) == n
	}
	return version < numberStep || build == 0
}

// DevBuild names build n on the way to the stable version next.
func DevBuild(next string, version int64, n int) (string, int64, error) {
	name := next + devMark + strconv.Itoa(n)
	number := version - numberStep + int64(n)
	if ChannelOf(next) == Dev || version%numberStep != 0 || !numbered(next, version) || n < 1 || n >= numberStep || !numbered(name, number) {
		return "", 0, errParameters
	}
	return name, number, nil
}

// Follows tells whether a system with the version have may go on to next. That
// is a newer one, with a single exception: a system that has left the
// development channel may return to the stable version its build came after.
func Follows(have, next int64, channel string) bool {
	if channel != Dev && devNumber(next) {
		return false
	}
	return next > have || channel != Dev && devNumber(have) && next == have-have%numberStep
}

func devNumber(version int64) bool { return version > numberStep && version%numberStep != 0 }

// Trusted is the root of one channel.
type Trusted struct {
	Channel string
	Root    []byte
}

// OpenChannel verifies a package against the roots in order. The version must
// belong to the channel whose key signed it.
func OpenChannel(f io.ReadSeeker, trusted []Trusted, now time.Time) (*Package, error) {
	refused := ErrNoTrust
	for i, t := range trusted {
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return nil, err
		}
		p, err := Open(f, t.Root, now)
		if err == nil {
			if ChannelOf(p.Release.Name) != t.Channel {
				return nil, ErrChannel
			}
			p.Channel = t.Channel
			return p, nil
		}
		if i == 0 || !errors.Is(err, ErrSignature) {
			refused = err
		}
	}
	return nil, refused
}

// SameRoot tells whether two roots share a key. The channels must not.
func SameRoot(a, b []byte) bool {
	x, errX := parseRoot(a)
	y, errY := parseRoot(b)
	if errX != nil || errY != nil {
		return bytes.Equal(a, b)
	}
	for id := range x.Signed.Keys {
		if y.Signed.Keys[id] != nil {
			return true
		}
	}
	return false
}

// Requests that choose the channel. The answer lies in ChannelFile, beside the
// status of the last package, which stays as it is.
const (
	ActionStable = "channel-stable"
	ActionDev    = "channel-dev"
	ChannelFile  = "channel.json"
)

// ChannelStatus is written by the helper only. With a Reason nothing changed.
type ChannelStatus struct {
	Channel string    `json:"channel"`
	Asked   string    `json:"asked"`
	Actor   string    `json:"actor"`
	At      time.Time `json:"at"`
	Reason  string    `json:"reason,omitempty"`
}

func (s ChannelStatus) Valid() bool {
	known := func(c string) bool { return c == Stable || c == Dev }
	return known(s.Channel) && known(s.Asked) && identifiers.Valid(s.Actor)
}
