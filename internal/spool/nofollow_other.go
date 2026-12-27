//go:build !unix

package spool

// Without O_NOFOLLOW the regular-file check after open still applies; the
// helpers only ship for Linux.
const oNoFollow = 0
