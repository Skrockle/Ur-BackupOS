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

func TestRestoreAuditCannotLoseOrForgeJobBinding(t *testing.T) {
	e := VaultEvent{Sequence: 1, Occurred: time.Now().UTC(), Actor: "operator", Subject: "restore-1", JobID: "restore-1", Action: "restore.requested", Accepted: true}
	if !VaultValid(e) {
		t.Fatal("bound restore audit rejected")
	}
	e.JobID = ""
	if VaultValid(e) {
		t.Fatal("accepted restore lost job binding")
	}
	e.JobID = "foreign"
	if VaultValid(e) {
		t.Fatal("accepted restore changed job identity")
	}
	e.Accepted = false
	if VaultValid(e) {
		t.Fatal("denied request acquired job binding")
	}
	e.JobID = ""
	if !VaultValid(e) {
		t.Fatal("sanitized denied request rejected")
	}
}

func TestCatalogAuditCannotLoseOrForgeJobBinding(t *testing.T) {
	e := VaultEvent{Sequence: 1, Occurred: time.Now().UTC(), Actor: "operator", Subject: "catalog-1", JobID: "catalog-1", Action: "catalog.requested", Accepted: true}
	if !VaultValid(e) {
		t.Fatal("bound restore audit rejected")
	}
	e.JobID = ""
	if VaultValid(e) {
		t.Fatal("accepted restore lost job binding")
	}
	e.JobID = "foreign"
	if VaultValid(e) {
		t.Fatal("accepted restore changed job identity")
	}
	e.Accepted = false
	if VaultValid(e) {
		t.Fatal("denied request acquired job binding")
	}
	e.JobID = ""
	if !VaultValid(e) {
		t.Fatal("sanitized denied request rejected")
	}
}
