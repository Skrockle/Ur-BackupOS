package restic

import "testing"

// The REST backend binding requires the pinned TLS CA: without it the
// binding is rejected (fail-closed), with it the engine identity accepts the
// network repository.
func TestRestBindingRequiresCACert(t *testing.T) {
	b := Binding{RepositoryKind: "rest", RepositoryURL: "rest:https://127.0.0.1:18432/"}
	if err := verifyConfig(b); err == nil {
		t.Fatal("REST binding without CA accepted")
	}
	b.CACertPath = "/tmp/ubos-lab-ca.pem"
	if err := verifyConfig(b); err != nil {
		t.Fatal("REST binding with CA rejected:", err)
	}
}
