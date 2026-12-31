package main

import (
	"encoding/json"
	"errors"
	"path/filepath"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/diskhealth"
	"ur-backupos/internal/poolusage"
	"ur-backupos/internal/server"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/updates"
)

// applianceSettings are the entries that are the same on every appliance. They
// belong to the program, not to the device: `serve --appliance` adds them in
// memory, so a new version brings its pages along and server.json stays as the
// version in the other slot knows it
// (docs/architecture/2026-12-27-appliance-settings.md).
func applianceSettings() server.Config {
	return server.Config{
		// Pool page: plan from lsblk, create/rebuild through the root helper
		// urbackupos-pool (spool from tmpfiles.d, slots below /mnt/ubos-pool).
		StorageDiskObservation: true,
		PoolSpoolDir:           "/var/lib/urbackupos-pool",
		PoolMountRoot:          "/mnt/ubos-pool",
		// What the disks report about themselves, from the root helper urbackupos-disks.
		DiskHealthFile: diskhealth.StatusFile,
		// Bucket limits through the root helper urbackupos-quota.
		QuotaSpoolDir: "/var/lib/urbackupos-quota",
		// Size and limit per bucket, measured by the same helper.
		BucketUsageFile: poolusage.StatusFile,
		// Networks for console and agents through the root helper urbackupos-firewall.
		FirewallSpoolDir: "/var/lib/urbackupos-firewall",
		// Address of the appliance through the root helper urbackupos-network.
		NetworkSpoolDir: "/var/lib/urbackupos-network",
		// Restart and power off through the root helper urbackupos-power.
		PowerSpoolDir: "/var/lib/urbackupos-power",
		// Updates through the root helper urbackupos-sysupdate.
		UpdateDir:      sysupdate.Directory,
		UpdateSpoolDir: sysupdate.Spool,
		// Search for new versions, without any right on the system.
		UpdateSourceDir: "/srv/ubos/server/update-source",
		// Configuration backup through the root helper urbackupos-config.
		ConfigDir:      configbackup.Directory,
		ConfigSpoolDir: configbackup.Spool,
		ConfigKeyDir:   configbackup.KeyDirectory,
		// System performance, read from the kernel by the server itself.
		LocalMetrics: true,
		// Notifications by mail and webhook, sealed with the key of the vault.
		NotifyDir: "/srv/ubos/server/notify",
		// When the console signs out by itself.
		SessionDir: "/srv/ubos/server/session",
		// Name, time zone and time servers through urbackupos-host.
		HostSpoolDir: "/var/lib/urbackupos-host",
		// First start: the recovery key until its owner keeps it.
		RecoveryKeyFile:   "/run/urbackupos-recovery/" + applianceRecoveryKey,
		RecoveryKeyMarker: filepath.Join(applianceDirectory, applianceRecoveryMarker),
		// System journal through the reader urbackupos-journal.
		JournalSocket: "/run/urbackupos-journal.sock",
	}
}

// readApplianceConfig reads the configuration of the device and adds the
// applianceSettings it does not name. An entry in the file always wins, also
// an empty one. The file is never written.
func readApplianceConfig(path string) (server.Config, error) {
	cfg, err := readServerConfig(path)
	if err != nil {
		return cfg, err
	}
	settings, err := json.Marshal(applianceSettings())
	if err != nil {
		return cfg, err
	}
	data, err := updates.ReadLocal(path, 16<<10, true)
	if err != nil {
		return cfg, errors.New("invalid private server configuration")
	}
	var add, have map[string]json.RawMessage
	if json.Unmarshal(settings, &add) != nil || json.Unmarshal(data, &have) != nil {
		return cfg, errors.New("invalid private server configuration")
	}
	for _, key := range applianceDeviceKeys {
		delete(add, key) // always present in the encoding, never a setting
	}
	for key, value := range add {
		if _, ok := have[key]; !ok {
			have[key] = value
		}
	}
	merged, err := json.Marshal(have)
	if err != nil {
		return cfg, err
	}
	cfg = server.Config{}
	if strictjson.Decode(merged, &cfg) != nil {
		return cfg, errors.New("invalid private server configuration")
	}
	return cfg, nil
}

// applianceDeviceKeys are the entries of server.json without omitempty.
var applianceDeviceKeys = []string{"listen", "certificate_file", "key_file", "client_ca_file", "clients"}
