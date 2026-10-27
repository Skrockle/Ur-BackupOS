package auditwire

import (
	"testing"
	"time"
)

func TestBatchContract(t *testing.T) {
	b := Batch{Format: 1, Instance: NewID(), ID: NewID(), Epoch: 1, Vault: []VaultEvent{{Sequence: 1, Occurred: time.Now().UTC(), Actor: "local-admin", Action: "vault.initialized", Accepted: true}}}
	if !b.Valid() {
		t.Fatal("valid batch rejected")
	}
	b.Vault[0].Sequence = 2
	if b.Valid() {
		t.Fatal("gap accepted")
	}
	b.Vault[0].Sequence = 1
	b.Vault[0].Actor = "secret/unsafe"
	if b.Valid() {
		t.Fatal("free audit text accepted")
	}
}
