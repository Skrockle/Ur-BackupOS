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
	required := os.Getenv("URBACKUPOS_REQUIRE_RESTORE_NAMESPACE") == "1"
	if _, err := Attributes(); err != nil {
		if required {
			t.Fatal("required namespace profile unavailable", err)
		}
		t.Skip("unprivileged namespace profile unavailable")
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"profile", "ordinary-process", "missing-mount", "missing-network", "wrong-mapping", "missing-capabilities"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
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
			output, err := cmd.CombinedOutput()
			if err != nil {
				var exited *exec.ExitError
				blocked := errors.Is(err, unix.EPERM) || errors.As(err, &exited) && exited.ExitCode() == 85
				if mode == "profile" && blocked && !required {
					t.Skipf("namespace profile denied by confirmed host policy; no restore qualification: %s", output)
				}
				t.Fatalf("namespace profile %s: %v %s", mode, err, output)
			}
		})
	}
}

func TestPrivateNamespaceChild(t *testing.T) {
	mode := os.Getenv("URBACKUPOS_RESTORE_VIEW_CHILD")
	if mode == "" {
		return
	}
	runtime.LockOSThread()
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
		read := func(path string) string {
			value, err := os.ReadFile(path)
			if err != nil {
				return ""
			}
			return strings.TrimSpace(string(value))
		}
		profile := read("/proc/thread-self/attr/current")
		restriction := read("/proc/sys/kernel/apparmor_restrict_unprivileged_userns")
		enabled := read("/sys/module/apparmor/parameters/enabled")
		ambient := ""
		for _, line := range strings.Split(read("/proc/thread-self/status"), "\n") {
			if strings.HasPrefix(line, "CapAmb:") {
				ambient = strings.TrimSpace(strings.TrimPrefix(line, "CapAmb:"))
			}
		}
		fmt.Fprintf(os.Stderr, "AppArmor current=%q restricted_userns=%q enabled=%q thread_ambient=%q\n", profile, restriction, enabled, ambient)
		if restrictedUserNamespace(caps, profile, restriction, enabled, ambient) {
			_, err := Enter(Files{})
			if !errors.Is(err, ErrView) || !strings.Contains(err.Error(), "namespace") {
				os.Exit(86)
			}
			fmt.Fprintln(os.Stderr, "confirmed restricted AppArmor namespace; productive Enter refused before roots or mounts")
			os.Exit(85)
		}
		os.Exit(82)
	}
	if !ownNamespace() {
		os.Exit(84)
	}
	os.Exit(0)
}

// Test-only host availability classification. No productive capability check is
// changed; only the exact documented restricted AppArmor profile is recognized.
func restrictedUserNamespace(caps [2]unix.CapUserData, profile, restriction, enabled, ambient string) bool {
	want := uint32(1<<unix.CAP_SYS_ADMIN | 1<<unix.CAP_SYS_CHROOT)
	return caps[0].Effective == 0 && caps[0].Permitted == 0 && caps[0].Inheritable == want && caps[1] == (unix.CapUserData{}) && profile == "unprivileged_userns (enforce)" && restriction == "1" && enabled == "Y" && ambient == fmt.Sprintf("%016x", want)
}
func TestRestrictedNamespaceClassificationRequiresCompleteHostEvidence(t *testing.T) {
	want := uint32(1<<unix.CAP_SYS_ADMIN | 1<<unix.CAP_SYS_CHROOT)
	caps := [2]unix.CapUserData{{Inheritable: want}, {}}
	profile, restriction, enabled, ambient := "unprivileged_userns (enforce)", "1", "Y", fmt.Sprintf("%016x", want)
	if !restrictedUserNamespace(caps, profile, restriction, enabled, ambient) {
		t.Fatal("known blocked profile not recognized")
	}
	for _, mode := range []string{"label", "restriction", "enabled", "ambient", "effective", "permitted", "inheritable", "high"} {
		t.Run(mode, func(t *testing.T) {
			c, p, r, e, a := caps, profile, restriction, enabled, ambient
			switch mode {
			case "label":
				p = "unconfined"
			case "restriction":
				r = "0"
			case "enabled":
				e = "N"
			case "ambient":
				a = "0000000000000000"
			case "effective":
				c[0].Effective = want
			case "permitted":
				c[0].Permitted = want
			case "inheritable":
				c[0].Inheritable = 0
			case "high":
				c[1].Effective = 1
			}
			if restrictedUserNamespace(c, p, r, e, a) {
				t.Fatal("incomplete or unexpected profile hidden", mode)
			}
		})
	}
}
