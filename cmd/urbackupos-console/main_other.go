//go:build !linux

// urbackupos-console only exists on the appliance.
package main

import "os"

func main() { os.Exit(3) }
