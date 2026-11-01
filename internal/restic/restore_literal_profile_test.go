package restic

import (
	"bytes"
	"encoding/json"
	"testing"
)

func TestLiteralRestoreProfileIsExplicitPinnedAndCannotUpgradeExistingRuntime(t *testing.T) {
	cfg, _, _ := destinationFixture(t)
	pins, err := restoreDestinationPins(cfg)
	if err != nil {
		t.Fatal(err)
	}
	m := runtimeManifest{Format: 1, RestoreTargets: true, RestoreDestinations: pins}
	old, err := json.Marshal(m)
	if err != nil || bytes.Contains(old, []byte("restore_literal_v2")) {
		t.Fatal("legacy manifest bytes widened")
	}
	root, guard, err := openRuntime(cfg, m, true)
	if err != nil {
		t.Fatal(err)
	}
	guard.Close()
	root.Close()
	m.RestoreLiteralV2 = true
	if root, guard, err := openRuntime(cfg, m, false); err == nil {
		guard.Close()
		root.Close()
		t.Fatal("literal profile silently upgraded existing runtime")
	}
	cfg.RestoreLiteralV2 = true
	if _, err := restoreDestinationPins(cfg); err != nil {
		t.Fatal(err)
	}
	cfg.RestoreTargets = false
	cfg.RestoreDestinations = nil
	if _, err := restoreDestinationPins(cfg); err == nil {
		t.Fatal("literal opt-in bypassed target provisioning")
	}
}
