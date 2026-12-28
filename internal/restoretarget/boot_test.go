package restoretarget

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	firstBoot  = "11111111-2222-4333-8444-555555555555"
	secondBoot = "66666666-7777-4888-9999-aaaaaaaaaaaa"
)

// Only two different, valid starts prove that the machine started again.
func TestRestartNeedsTwoKnownStarts(t *testing.T) {
	for _, tc := range []struct {
		name, reserved, current string
		restarted               bool
	}{
		{"another start", firstBoot, secondBoot, true},
		{"same start", firstBoot, firstBoot, false},
		{"current start unknown", firstBoot, "", false},
		{"current start malformed", firstBoot, "x", false},
		{"current start in capitals", firstBoot, strings.ToUpper(secondBoot), false},
		{"current start zero", firstBoot, "00000000-0000-0000-0000-000000000000", false},
		{"older reservation", "", secondBoot, false},
	} {
		journal, _, b, r := fixture(t)
		box, err := prepare(journal, b, r, tc.reserved, syncRoot)
		if err != nil {
			t.Fatal(tc.name, err)
		}
		box.Close()
		box, err = Open(journal, b, r)
		if err != nil {
			t.Fatal(tc.name, err)
		}
		if got := box.RestartedSince(tc.current); got != tc.restarted {
			t.Error(tc.name, got)
		}
		if box.RecordsStart() != (tc.reserved != "") {
			t.Error(tc.name, "recorded start")
		}
		if _, err := box.Root(); err != nil {
			t.Error(tc.name, err)
		}
		box.Close()
	}
	if (*Box)(nil).RestartedSince(secondBoot) || (*Box)(nil).RecordsStart() {
		t.Error("missing box counts as restarted")
	}
}

func TestReservationFormatsStayDistinct(t *testing.T) {
	journal, _, b, r := fixture(t)
	for name, change := range map[string]func(*reservation){
		"new format without start":    func(v *reservation) { v.BootID = "" },
		"new format, malformed start": func(v *reservation) { v.BootID = "x" },
		"old format with start":       func(v *reservation) { v.Format = 1 },
		"unknown format":              func(v *reservation) { v.Format = 3 },
		"another job":                 func(v *reservation) { v.Request.JobID = "other" },
		"another destination":         func(v *reservation) { v.DestinationDigest = strings.Repeat("0", 64) },
	} {
		v := reserve(r, b, firstBoot)
		if !v.valid(r, b) {
			t.Fatal("own reservation refused")
		}
		change(&v)
		if v.valid(r, b) {
			t.Error(name)
		}
	}
	// The older form keeps its exact bytes: existing records stay bound.
	raw, err := json.Marshal(reserve(r, b, ""))
	if err != nil || strings.Contains(string(raw), "boot_id") || !reserve(r, b, "").valid(r, b) {
		t.Fatal("older reservation changed", string(raw), err)
	}
	box, err := prepare(journal, b, r, firstBoot, syncRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer box.Close()
	path := filepath.Join(journal, "reservation.json")
	stored, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(stored), firstBoot, secondBoot, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if box, err := Open(journal, b, r); err == nil {
		box.Close()
		t.Fatal("changed start accepted against its confirmation")
	}
}

func TestCurrentBootIsUsable(t *testing.T) {
	if _, err := os.Stat("/proc/sys/kernel/random/boot_id"); err != nil {
		t.Skip("no start id on this system")
	}
	if !validBoot(CurrentBoot()) {
		t.Fatal("start of the machine unknown")
	}
}
