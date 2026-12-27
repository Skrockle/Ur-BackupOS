//go:build linux && amd64

package sourceguard

import (
	"runtime"
	"unsafe"

	"golang.org/x/sys/unix"
)

// DenyOwnerChange makes every chown call of this thread and of what it then
// executes fail with EPERM. The user namespace knows only the service user;
// without this filter a foreign owner is answered with EINVAL, which the
// engine counts as a failed restore. It removes a right and grants none.
// Call it on the locked thread, after the boundary and directly before exec.
func DenyOwnerChange() error {
	const (
		archOffset, numberOffset = 4, 0
		x32Bit                   = 0x40000000
		allow                    = unix.SECCOMP_RET_ALLOW
		deny                     = unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM)
	)
	load := func(offset uint32) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: offset}
	}
	jump := func(op uint16, k uint32, yes, no uint8) unix.SockFilter {
		return unix.SockFilter{Code: unix.BPF_JMP | op | unix.BPF_K, Jt: yes, Jf: no, K: k}
	}
	filter := []unix.SockFilter{
		load(archOffset),
		jump(unix.BPF_JEQ, unix.AUDIT_ARCH_X86_64, 0, 7), // another ABI numbers its calls differently
		load(numberOffset),
		jump(unix.BPF_JGE, x32Bit, 5, 0),
		jump(unix.BPF_JEQ, unix.SYS_CHOWN, 4, 0),
		jump(unix.BPF_JEQ, unix.SYS_FCHOWN, 3, 0),
		jump(unix.BPF_JEQ, unix.SYS_LCHOWN, 2, 0),
		jump(unix.BPF_JEQ, unix.SYS_FCHOWNAT, 1, 0),
		{Code: unix.BPF_RET | unix.BPF_K, K: allow},
		{Code: unix.BPF_RET | unix.BPF_K, K: deny},
	}
	program := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0) != nil {
		return ErrBoundary
	}
	_, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, 0, uintptr(unsafe.Pointer(&program)))
	runtime.KeepAlive(filter)
	if errno != 0 {
		return ErrBoundary
	}
	return nil
}
