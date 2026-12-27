package restoretarget

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

const otherDevice = "00000000000000000000000000000000000000000000000000000000000000aa"

func changeReady(t *testing.T, journal string, change func(*ready)) {
	t.Helper()
	path := filepath.Join(journal, "ready", "ready.json")
	data, err := os.ReadFile(path)
	var r ready
	if err != nil || json.Unmarshal(data, &r) != nil {
		t.Fatal("fixture", err)
	}
	change(&r)
	if data, err = json.Marshal(r); err != nil || os.WriteFile(path, data, 0o600) != nil {
		t.Fatal("fixture", err)
	}
}

// A finished restore stays recognized when the disks are numbered differently.
func TestBoxSurvivesAnotherDeviceNumber(t *testing.T) {
	for name, c := range map[string]struct {
		change func(*ready)
		ok     bool
	}{
		"another number":           {func(r *ready) { r.RootIdentity = otherDevice }, true},
		"another file system":      {func(r *ready) { r.StableIdentity = otherDevice }, false},
		"old format, same number":  {func(r *ready) { r.Format, r.StableIdentity = 1, "" }, true},
		"old format, other number": {func(r *ready) { r.Format, r.StableIdentity, r.RootIdentity = 1, "", otherDevice }, false},
		"unknown format":           {func(r *ready) { r.Format = 3 }, false},
		"mixed format":             {func(r *ready) { r.Format = 1 }, false},
	} {
		journal, root, b, r := fixture(t)
		box, err := Prepare(journal, b, r)
		if err != nil {
			t.Fatal(err)
		}
		box.Close()
		changeReady(t, journal, c.change)
		for range 2 { // the second time with the completion of an old record
			box, err := Open(journal, b, r)
			if (err == nil) != c.ok {
				t.Errorf("%s: %v", name, err)
			}
			if err == nil {
				if _, err = box.Root(); err != nil || name == "another number" && box.Identity() != otherDevice {
					t.Errorf("%s: %v", name, err)
				}
				box.Close()
			}
		}
		if completed, _ := filepath.Glob(filepath.Join(journal, "ready", "directory-identity-*")); (len(completed) == 1) != (name == "old format, same number") {
			t.Errorf("%s: completions %v", name, completed)
		}
		if !c.ok {
			continue
		}
		path := filepath.Join(root, "restore-"+r.ExecutionID)
		if err := errors.Join(os.Rename(path, filepath.Join(root, "old")), os.Mkdir(path, 0o700)); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(journal, b, r); err == nil {
			t.Errorf("%s: replaced box accepted", name)
		}
	}
}
