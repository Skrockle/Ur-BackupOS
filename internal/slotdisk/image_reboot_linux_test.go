package slotdisk

import (
	"os"
	"strings"
	"testing"
)

func readImageFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../../" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// A driver that waits for the host forever must not keep a restart from
// happening, least of all the one after an update.
func TestImageRestartCannotHang(t *testing.T) {
	script := readImageFile(t, "scripts/image/build-image.sh")
	driver := strings.Index(script, `deploy/appliance/modprobe.d/urbackupos.conf" "$root/usr/lib/modprobe.d/`)
	initramfs := strings.Index(script, `chroot "$root" dracut `)
	if driver < 0 || initramfs < driver {
		t.Error("the initramfs does not know the blocked driver")
	}
	if !strings.Contains(script, `install -m 0755 "$repo/deploy/appliance/system-shutdown/urbackupos-reboot-guard" "$root/usr/lib/systemd/system-shutdown/`) {
		t.Error("the image misses the guard")
	}
	if !strings.Contains(script, " panic=10 ") {
		t.Error("a panic does not restart the appliance")
	}
	if !strings.Contains(readImageFile(t, "deploy/appliance/modprobe.d/urbackupos.conf"), "\nblacklist qxl\n") {
		t.Error("qxl is not blocked")
	}
	guard := readImageFile(t, "deploy/appliance/system-shutdown/urbackupos-reboot-guard")
	only, panics := strings.Index(guard, "\n[ \"$1\" = reboot ] || exit 0\n"), strings.Index(guard, "echo 1 > /proc/sys/kernel/hung_task_panic\n")
	if only < 0 || panics < only {
		t.Error("the guard is not limited to a restart")
	}
}
