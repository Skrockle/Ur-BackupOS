package server

import (
	"testing"
	"ur-backupos/internal/restreceiver"
)

func TestNativeServerCannotAcceptUnstartedReceiver(t *testing.T) {
	for _, receiver := range []*restreceiver.Receiver{nil, {}} {
		if s, e := NewWithReceiver(Config{}, receiver, nil); e == nil {
			s.Close()
			t.Fatal("unstarted native process accepted")
		}
	}
}
func TestNativeProtectionUsesPathComponents(t *testing.T) {
	for _, c := range []struct {
		parent, child string
		want          bool
	}{
		{"/private/state", "/private/state", true}, {"/private/state", "/private/state/native", true},
		{"/private/state", "/private/state-other", false}, {"/private/state", "/private/native", false},
	} {
		if pathContains(c.parent, c.child) != c.want {
			t.Fatal("protected path relationship", c)
		}
	}
}
