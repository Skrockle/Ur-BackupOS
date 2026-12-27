package server

import (
	"time"

	"golang.org/x/sys/unix"
)

// readClock asks the kernel what the time service told it. Reading needs no
// rights; chronyd keeps the mark up to date (rtcsync).
func readClock() (clockState, bool) {
	var t unix.Timex
	if _, err := unix.Adjtimex(&t); err != nil {
		return clockState{}, false
	}
	return clockState{Synchronized: t.Status&unix.STA_UNSYNC == 0, MaxError: time.Duration(t.Maxerror) * time.Microsecond}, true
}
