//go:build !unix

package main

import "errors"

func execEngine(string, []string, []string) error {
	return errors.New("not supported on this platform")
}
