//go:build !unix

package server

// Without O_NOFOLLOW the regular-file check after open still applies; the
// firewall helper only ships for Linux.
const oNoFollow = 0
