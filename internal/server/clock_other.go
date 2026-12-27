//go:build !linux

package server

func readClock() (clockState, bool) { return clockState{}, false }
