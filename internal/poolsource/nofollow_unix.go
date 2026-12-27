//go:build unix

package poolsource

import "syscall"

// O_NONBLOCK keeps a FIFO planted by the unprivileged user from blocking the helper.
const oNoFollow = syscall.O_NOFOLLOW | syscall.O_NONBLOCK
