//go:build !unix

package poolsource

// Without O_NOFOLLOW the regular-file check after open still applies; the
// helper only ships for Linux.
const oNoFollow = 0
