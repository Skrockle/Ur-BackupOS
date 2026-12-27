package state

import "testing"

// lowLedgers sets the limits that a test can fill.
func lowLedgers(t *testing.T) {
	t.Helper()
	vault, identity, jobs := maxVaultEvents, maxIdentityEvents, maxJobs
	maxVaultEvents, maxIdentityEvents = 8192, 8192
	maxJobs = 4096
	t.Cleanup(func() { maxVaultEvents, maxIdentityEvents, maxJobs = vault, identity, jobs })
}
