package slotdisk

import (
	"os"
	"strings"
	"testing"
)

// Nobody sits next to the appliance. A hung kernel has to restart on its own,
// and the restart needs the panic timeout of both slots.
func TestImageRestartsAfterAHang(t *testing.T) {
	script, err := os.ReadFile("../../scripts/image/build-image.sh")
	if err != nil {
		t.Fatal(err)
	}
	text := string(script)
	for _, want := range []string{
		`[Manager]\nRuntimeWatchdogSec=60\n`,
		`kernel.hung_task_timeout_secs = 300\n`,
		`kernel.hung_task_check_interval_secs = 60\n`,
		`kernel.hung_task_panic = 1\n`,
		" panic=10 ",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the image misses %q", want)
		}
	}
}
