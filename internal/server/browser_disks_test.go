package server

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/diskhealth"
	"ur-backupos/internal/spool"
)

func syntheticDisks(at time.Time) diskhealth.Status {
	yes, no := true, false
	warm, hours, none, some, lost, worn := 34, uint64(21034), uint64(0), uint64(8), uint64(2), 3
	return diskhealth.Status{At: at, Disks: []diskhealth.Disk{
		{Serial: "OTHER", Model: "Lab Extra"},
		{Serial: "SYS", Model: "Lab NVMe", System: true, At: at, Passed: &yes, Temperature: &warm, Hours: &hours, Unreadable: &none, Worn: &worn},
		{Serial: "LAB0001", Model: "Lab Disk", At: at, Passed: &no, Hours: &hours},
		{Serial: "LAB0000", Model: "Lab Disk", Asleep: true, At: at.Add(-time.Hour), Passed: &yes, Temperature: &warm, Replaced: &some, Unreadable: &lost},
	}}
}

func attachSyntheticDisks(t *testing.T, ui *browserUI, s diskhealth.Status) {
	t.Helper()
	if ui.diskHealthFile == "" {
		ui.diskHealthFile = filepath.Join(t.TempDir(), "disks.json")
	}
	if err := spool.Write(ui.diskHealthFile, s, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDisksPageOverviewAndDiagnostics(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	f := browserFixtureWithConfig(t, false, false, nil, true)
	ui := f.server.browser
	v := browserView{Language: "en", Zone: time.UTC, CanStorage: true}
	if ui.disksView(v, now) != nil || len(ui.diskPoints(v, now)) != 0 {
		t.Fatal("disks without the helper")
	}
	ui.poolHealth = poolHealthFixture(t, -1)
	ui.poolHealth.health(context.Background())
	ui.diskHealthFile = filepath.Join(t.TempDir(), "disks.json")
	if view := ui.disksView(v, now); view == nil || view.At != "" || len(view.Disks) != 0 {
		t.Fatalf("%+v", view)
	}
	attachSyntheticDisks(t, ui, syntheticDisks(now))
	view := ui.disksView(v, now)
	var got []string
	for _, d := range view.Disks {
		got = append(got, strings.Join([]string{d.Name, d.StateKey, d.Temperature, d.Hours, d.Sectors, d.Worn}, "|"))
	}
	want := "Disk s0|attention|34 °C||8 replaced, 2 unreadable|\nDisk s1|failed||21,034||\nSystem disk|succeeded|34 °C|21,034|0|3 %\nOTHER|||||"
	if strings.Join(got, "\n") != want || !view.Disks[0].Asleep || view.Disks[0].At == "" {
		t.Fatalf("%s", strings.Join(got, "\n"))
	}
	if got := ui.warmestDisk(v, now); got != "34 °C, Disk s0" {
		t.Fatal(got)
	}
	points := ui.diskPoints(v, now)
	if len(points) != 2 || points[0].State != "attention" || points[0].Text != "Disk needs attention: Disk s0" || points[0].Detail != "Unreadable sectors: 2, Replaced sectors: 8" || points[1].State != "failed" || points[1].Text != "Disk expects to fail: Disk s1" {
		t.Fatalf("%+v", points)
	}
	if v.CanStorage = false; len(ui.diskPoints(v, now)) != 0 {
		t.Fatal("disks shown without the right")
	}
	v.CanStorage = true
	if ui.diskPoints(v, now.Add(3*time.Hour)) != nil || ui.disksView(v, now.Add(3*time.Hour)).At != "" {
		t.Fatal("old values shown")
	}
}

func TestNotifierReportsDiskVerdictsOnce(t *testing.T) {
	n, _, tick := watched(t)
	n.ui.poolHealth = &poolHealthWatch{wait: time.Second, now: n.now, observe: poolHealthFixture(t, -1).observe, use: func(string) (slotUse, error) { return slotUse{50, 100, ""}, nil }}
	yes, no := true, false
	set := func(disk diskhealth.Disk) []string {
		t.Helper()
		disk.Serial = "LAB0003"
		attachSyntheticDisks(t, n.ui, diskhealth.Status{At: n.now().Add(time.Minute), Disks: []diskhealth.Disk{disk}})
		return tick(time.Minute)
	}
	count := func(c uint64) *uint64 { return &c }
	none(t, set(diskhealth.Disk{Passed: &yes, Replaced: count(0)}))
	one(t, set(diskhealth.Disk{Passed: &yes, Replaced: count(1)}), "Disk needs attention: Disk s3", "Replaced sectors: 1", `"disk-health"`)
	none(t, set(diskhealth.Disk{Passed: &yes, Replaced: count(9)}))
	none(t, set(diskhealth.Disk{}))
	none(t, tick(5*time.Hour)) // no values for a while is no all-clear
	none(t, set(diskhealth.Disk{Passed: &yes, Replaced: count(9)}))
	one(t, set(diskhealth.Disk{Passed: &no, Replaced: count(9)}), "Disk expects to fail: Disk s3")
	none(t, set(diskhealth.Disk{Passed: &yes, Replaced: count(0)}))
	one(t, set(diskhealth.Disk{Passed: &no}), "Disk expects to fail: Disk s3")
}
