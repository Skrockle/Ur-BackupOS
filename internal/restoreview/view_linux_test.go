//go:build linux && amd64

package restoreview

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestPrivateNamespaceProfile(t *testing.T) {
	_, err := Attributes()
	if err != nil {
		t.Skip("unprivileged namespace profile unavailable")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for _, mode := range []string{"profile", "ordinary-process", "missing-mount", "missing-network", "wrong-mapping", "missing-capabilities"} {
		fresh, err := Attributes()
		if err != nil {
			t.Fatal(err)
		}
		switch mode {
		case "ordinary-process":
			fresh = nil
		case "missing-mount":
			fresh.Cloneflags &^= unix.CLONE_NEWNS
		case "missing-network":
			fresh.Cloneflags &^= unix.CLONE_NEWNET
		case "wrong-mapping":
			fresh.UidMappings[0].ContainerID++
		case "missing-capabilities":
			fresh.AmbientCaps = nil
		}
		cmd := exec.CommandContext(ctx, self, "-test.run=^TestPrivateNamespaceChild$")
		cmd.SysProcAttr = fresh
		cmd.Env = []string{"URBACKUPOS_RESTORE_VIEW_CHILD=" + mode}
		if output, err := cmd.CombinedOutput(); err != nil {
			if mode == "profile" && errors.Is(err, unix.EPERM) {
				t.Skip("unprivileged namespaces denied by host policy; no restore qualification")
			}
			t.Fatalf("namespace profile %s: %v %s", mode, err, output)
		}
	}
}

func TestPrivateNamespaceChild(t *testing.T) {
	mode := os.Getenv("URBACKUPOS_RESTORE_VIEW_CHILD")
	if mode == "" {
		return
	}
	if mode != "profile" {
		_, err := Enter(Files{})
		if !errors.Is(err, ErrView) || !strings.Contains(err.Error(), "namespace") {
			os.Exit(83)
		}
		os.Exit(0)
	}
	if os.Getpid() <= 1 || os.Getppid() <= 0 || os.Geteuid() == 0 {
		os.Exit(80)
	}
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var caps [2]unix.CapUserData
	if unix.Capget(&header, &caps[0]) != nil {
		os.Exit(81)
	}
	want := uint32(1<<unix.CAP_SYS_ADMIN | 1<<unix.CAP_SYS_CHROOT)
	if caps[0].Effective != want || caps[0].Permitted != want || caps[1].Effective != 0 || caps[1].Permitted != 0 {
		fmt.Fprintf(os.Stderr, "namespace capabilities effective=%08x:%08x permitted=%08x:%08x inherited=%08x:%08x expected-low=%08x\n", caps[1].Effective, caps[0].Effective, caps[1].Permitted, caps[0].Permitted, caps[1].Inheritable, caps[0].Inheritable, want)
		for _, name := range []string{"CapBnd:", "CapAmb:", "NoNewPrivs:", "Seccomp:"} {
			status, err := os.ReadFile("/proc/self/status")
			if err != nil {
				continue
			}
			for _, line := range strings.Split(string(status), "\n") {
				if strings.HasPrefix(line, name) {
					fmt.Fprintln(os.Stderr, line)
				}
			}
		}
		os.Exit(82)
	}
	if !ownNamespace() {
		os.Exit(84)
	}
	os.Exit(0)
}
