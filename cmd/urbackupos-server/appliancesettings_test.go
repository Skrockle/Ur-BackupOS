package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"ur-backupos/internal/server"
	"ur-backupos/internal/testsupport"
)

// Entries of a device, written once at the first start or by a person.
var perDevice = []string{
	"listen", "certificate_file", "key_file", "client_ca_file", "server_ca_file", "clients", "state_dir", "managed_identities",
	"browser_origin", "agent_plans", "allow_private_listen", "web_listen", "console_accounts", "client_issuer",
}

// Entries an appliance never has by itself.
var notOnAppliance = []string{
	"audit_witness_file", "storage_observation_file", "local_jobs", "agent_completion", "agent_dispatch", "host_metrics", "web_acme", "test_password_login",
}

func configKeys(t *testing.T, cfg server.Config) []string {
	t.Helper()
	raw, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]json.RawMessage
	if err = json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return slices.Sorted(maps.Keys(m))
}

// A new entry in server.Config needs a decision: a setting of every appliance,
// an entry of the device, which existing devices then do not have, or neither.
func TestEveryServerEntryIsDecidedForTheAppliance(t *testing.T) {
	settings := slices.DeleteFunc(configKeys(t, applianceSettings()), func(k string) bool { return slices.Contains(applianceDeviceKeys, k) })
	known := slices.Concat(settings, perDevice, notOnAppliance)
	var all []string
	for i := range reflect.TypeFor[server.Config]().NumField() {
		name, _, _ := strings.Cut(reflect.TypeFor[server.Config]().Field(i).Tag.Get("json"), ",")
		all = append(all, name)
	}
	slices.Sort(known)
	slices.Sort(all)
	if !slices.Equal(known, all) {
		t.Fatalf("undecided or doubled entries\n have %v\n want %v", known, all)
	}
	// The version in the other slot refuses unknown entries. Rewriting the file
	// for a new address must not add any.
	core := configKeys(t, server.Config{})
	if want := slices.Sorted(slices.Values(applianceDeviceKeys)); !slices.Equal(core, want) {
		t.Fatalf("an unused entry is written: %v, want %v", core, want)
	}
}

func TestApplianceSettingsFillOnlyWhatIsMissing(t *testing.T) {
	dir := testsupport.TempDir(t)
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "server.json")
	// The configuration of a device from before the configuration backup.
	old := []byte(`{"listen":"192.168.1.5:9300","certificate_file":"/c","key_file":"/k","client_ca_file":"/a","clients":[],"pool_spool_dir":"/elsewhere","journal_socket":"","storage_disk_observation":false}` + "\n")
	if err := os.WriteFile(path, old, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := readApplianceConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	want := applianceSettings()
	want.Listen, want.CertificateFile, want.KeyFile, want.ClientCAFile, want.Clients = "192.168.1.5:9300", "/c", "/k", "/a", []server.Client{}
	want.PoolSpoolDir, want.JournalSocket, want.StorageDiskObservation = "/elsewhere", "", false
	if !reflect.DeepEqual(cfg, want) {
		t.Fatalf("got %+v\nwant %+v", cfg, want)
	}
	if plain, err := readServerConfig(path); err != nil || plain.ConfigDir != "" {
		t.Fatal("settings added without --appliance", err)
	}
	if now, err := os.ReadFile(path); err != nil || !bytes.Equal(now, old) {
		t.Fatal("configuration changed", err)
	}
	for _, bad := range []string{`{"listen":"x","unknown":1}`, `{"listen":"x","listen":"y"}`, `[]`} {
		if err := os.WriteFile(path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readApplianceConfig(path); err == nil {
			t.Fatal("accepted", bad)
		}
	}
}

// Whatever the server may write must exist before its unit starts, also on a
// device whose service area comes from an older version.
func TestServerDirectoriesAreCreatedAfterTheMount(t *testing.T) {
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join("../../deploy/appliance", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	created := map[string]bool{}
	for line := range strings.Lines(read("tmpfiles.d/urbackupos.conf")) {
		if f := strings.Fields(line); len(f) > 1 && f[0] == "d" {
			created[f[1]] = true
		}
	}
	unit := read("systemd/urbackupos-server.service")
	for line := range strings.Lines(unit) {
		if paths, ok := strings.CutPrefix(line, "ReadWritePaths="); ok {
			for _, p := range strings.Fields(paths) {
				if !created[p] {
					t.Error("not created by tmpfiles:", p)
				}
			}
		}
	}
	directories := read("systemd/urbackupos-directories.service")
	if !strings.Contains(unit, "server.json --appliance\n") || !strings.Contains(unit, "Wants=network-online.target urbackupos-directories.service ") || !strings.Contains(directories, "Before=urbackupos-sysupdate-boot.service urbackupos-setup.service urbackupos-server.service\n") {
		t.Error("server unit does not wait for its directories")
	}
}

// Without this entry lsblk hides the open pool disks from the server, and the
// storage page never sees the pool.
func TestServerUnitMayLookUpOpenPoolDisksButNotReadThem(t *testing.T) {
	data, err := os.ReadFile("../../deploy/appliance/systemd/urbackupos-server.service")
	if err != nil {
		t.Fatal(err)
	}
	unit := string(data)
	for _, want := range []string{"\nDevicePolicy=closed\n", "\nDeviceAllow=block-device-mapper m\n"} {
		if !strings.Contains(unit, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, line := range strings.Split(unit, "\n") {
		if (strings.HasPrefix(line, "After=") || strings.HasPrefix(line, "Wants=")) && !strings.Contains(line, "modprobe@dm_mod.service") {
			t.Errorf("the device name is unknown before its module is loaded: %s", line)
		}
	}
}

// The service ends and starts again to take over new plans. Without these
// lines a download or an agent in that moment gets a connection error.
func TestServerUnitHoldsItsPortsOverARestart(t *testing.T) {
	data, err := os.ReadFile("../../deploy/appliance/systemd/urbackupos-server.service")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"\nNotifyAccess=main\n", "\nFileDescriptorStoreMax=4\n", "\nRestartSec=3s\n", "\nStartLimitIntervalSec=0\n"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("missing %q", want)
		}
	}
}
