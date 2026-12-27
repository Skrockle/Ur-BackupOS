package diskhealth

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/spool"
	"ur-backupos/internal/testsupport"
)

var now = time.Date(2026, 12, 27, 18, 0, 0, 0, time.UTC)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		name, report                               string
		verdict                                    Verdict
		model                                      string
		temperature, hours, replaced, unread, worn int // -1: not reported
	}{
		{"good disk", `{"model_name":"WDC WD40EFRX-68N32N0","smart_status":{"passed":true},"temperature":{"current":34},"power_on_time":{"hours":21034},"ata_smart_attributes":{"table":[{"id":5,"raw":{"value":0}},{"id":197,"raw":{"value":0}},{"id":198,"raw":{"value":0}}]}}`, Good, "WDC WD40EFRX-68N32N0", 34, 21034, 0, 0, -1},
		{"lost sectors", `{"smart_status":{"passed":true},"ata_smart_attributes":{"table":[{"id":5,"raw":{"value":8}},{"id":197,"raw":{"value":2}},{"id":198,"raw":{"value":1}}]}}`, Worse, "", -1, -1, 8, 2, -1},
		{"expects failure", `{"smart_status":{"passed":false},"temperature":{"current":51}}`, Failing, "", 51, -1, -1, -1, -1},
		{"nvme", `{"model_name":"Samsung SSD 990 PRO 2TB","smart_status":{"passed":true,"nvme":{"value":0}},"nvme_smart_health_information_log":{"percentage_used":3,"media_errors":0},"temperature":{"current":41},"power_on_time":{"hours":900}}`, Good, "Samsung SSD 990 PRO 2TB", 41, 900, -1, 0, 3},
		{"worn out", `{"smart_status":{"passed":true},"nvme_smart_health_information_log":{"percentage_used":104,"media_errors":0}}`, Worse, "", -1, -1, -1, 0, 104},
		{"sas", `{"scsi_model_name":"SEAGATE ST4000NM0023","smart_status":{"passed":true},"scsi_grown_defect_list":0,"power_on_time":{"hours":7,"minutes":3}}`, Good, "SEAGATE ST4000NM0023", -1, 7, 0, -1, -1},
		{"no smart", `{"model_name":"QEMU HARDDISK","smart_support":{"available":false}}`, Unknown, "QEMU HARDDISK", -1, -1, -1, -1, -1},
		{"odd values", `{"model_name":"  a<b>\u0000c  ","smart_status":{"passed":true},"temperature":{"current":0},"ata_smart_attributes":{"table":[{"id":5,"raw":{"value":281474976710655}}]}}`, Good, "a b c", -1, -1, -1, -1, -1},
	} {
		d, err := Parse([]byte(c.report), now)
		if err != nil || d.Verdict() != c.verdict || d.Model != c.model {
			t.Errorf("%s: %+v %s %v", c.name, d, d.Verdict(), err)
		}
		i := func(p *int) int {
			if p == nil {
				return -1
			}
			return *p
		}
		u := func(p *uint64) int {
			if p == nil {
				return -1
			}
			return int(*p)
		}
		if i(d.Temperature) != c.temperature || u(d.Hours) != c.hours || u(d.Replaced) != c.replaced || u(d.Unreadable) != c.unread || i(d.Worn) != c.worn {
			t.Errorf("%s: %+v", c.name, d)
		}
		if d.At.IsZero() != (c.verdict == Unknown) {
			t.Errorf("%s: time %v", c.name, d.At)
		}
	}
	if _, err := Parse([]byte("smartctl 7.4"), now); err == nil {
		t.Error("no report accepted")
	}
}

func TestRead(t *testing.T) {
	file := filepath.Join(testsupport.TempDir(t), "status.json")
	if _, err := Read(file, now); err == nil {
		t.Fatal("missing status accepted")
	}
	passed := true
	if err := spool.Write(file, Status{At: now, Disks: []Disk{{Serial: "A", Passed: &passed, At: now}}}, 0o644); err != nil {
		t.Fatal(err)
	}
	if s, err := Read(file, now.Add(Lifetime)); err != nil || len(s.Disks) != 1 || s.Disks[0].Verdict() != Good {
		t.Fatalf("%+v %v", s, err)
	}
	for _, at := range []time.Time{now.Add(Lifetime + time.Second), now.Add(-2 * time.Minute)} {
		if _, err := Read(file, at); err == nil {
			t.Fatal("status of another time accepted")
		}
	}
	if err := os.WriteFile(file, []byte(`{"at":"2026-12-27T18:00:00Z","disks":[],"more":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(file, now); err == nil {
		t.Fatal("unknown field accepted")
	}
}
