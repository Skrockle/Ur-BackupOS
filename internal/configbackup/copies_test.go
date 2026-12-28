package configbackup

import (
	"testing"
	"time"
)

func TestSurplus(t *testing.T) {
	start := time.Date(2026, 12, 27, 23, 0, 0, 0, time.UTC)
	var copies []Copy
	for i := range 24 * 40 { // hourly for forty days
		copies = append(copies, Copy{Name: CopyName(start.Add(-time.Duration(i) * time.Hour))})
	}
	copies = append(copies, Copy{Name: "note.txt"})
	left := func(inPool bool) (kept []string) {
		gone := map[string]bool{}
		for _, name := range Surplus(copies, inPool) {
			gone[name] = true
		}
		if gone["note.txt"] {
			t.Fatal("foreign file")
		}
		for _, c := range copies {
			if !gone[c.Name] {
				kept = append(kept, c.Name)
			}
		}
		return kept
	}
	if kept := left(false); len(kept) != 11 || kept[9] != "20261227T140000Z.age" {
		t.Fatal(kept)
	}
	// Ten newest, and the last of the 29 days before.
	if kept := left(true); len(kept) != 40 || kept[10] != "20261226T230000Z.age" || kept[38] != "20261128T230000Z.age" {
		t.Fatal(kept)
	}
	// Every count with the foreign file. 95 MiB: a state database of 240 MiB and room.
	for _, c := range []struct {
		mib          int64
		device, pool int
	}{{45, 11, 40}, {95, 11, 40}, {300, 4, 14}, {5000, 2, 2}} {
		for i := range copies {
			copies[i].Size = c.mib << 20
		}
		device, pool := left(false), left(true)
		if len(device) != c.device || len(pool) != c.pool || device[0] != "20261227T230000Z.age" || pool[0] != device[0] {
			t.Fatal(c, len(device), len(pool))
		}
	}
	for _, name := range []string{"20261327T140000Z.age", "x", "20261227T140000Z.age.1", ""} {
		if _, ok := CopyTime(name); ok {
			t.Fatal(name)
		}
	}
}
