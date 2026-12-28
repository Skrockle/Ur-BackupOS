package restoretarget

import (
	"os"
	"strings"
)

// CurrentBoot names the current start of the machine. It is empty where the
// kernel does not provide one; then nothing ever counts as ended by a restart.
func CurrentBoot() string {
	raw, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	id := strings.TrimSuffix(string(raw), "\n")
	if err != nil || !validBoot(id) {
		return ""
	}
	return id
}

func validBoot(id string) bool {
	if len(id) != 36 {
		return false
	}
	for i, c := range id {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return id != "00000000-0000-0000-0000-000000000000"
}
