//go:build !linux

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "urbackupos-sysupdate runs on the appliance only")
	os.Exit(1)
}
