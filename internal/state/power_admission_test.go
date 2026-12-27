package state

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/witness"
)

// The store-owned sleep admission confirms audit durability and a fresh
// independently verified state backup in one bounded flow. Host evidence
// remains the separate qualified helper's obligation.
func TestPowerAdmissionConfirmsDurableAuditAndVerifiedBackup(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	if err := s.NoteIdentityDenial(ctx, Denied{}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	info, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	independent, err := witness.Initialize(ctx, filepath.Join(t.TempDir(), "external"), info.Instance, strings.Repeat("e", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer independent.Close()
	sink := &directAuditSink{store: independent, fp: strings.Repeat("e", 64)}
	destination := filepath.Join(t.TempDir(), "admission-backup")
	admission, err := s.PowerAdmission(ctx, sink, destination, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if !admission.AuditDurable || !admission.StateBackupDurable {
		t.Fatalf("admission incomplete: %+v", admission)
	}
	if _, err = os.Stat(filepath.Join(destination, "state.db")); err != nil {
		t.Fatal("verified backup copy missing", err)
	}
}

func TestPowerAdmissionReportsUnconfirmedAuditWithoutWitness(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	destination := filepath.Join(t.TempDir(), "admission-backup")
	admission, err := s.PowerAdmission(ctx, nil, destination, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if admission.AuditDurable {
		t.Fatal("audit without independent copy reported durable")
	}
	if !admission.StateBackupDurable {
		t.Fatal("verified state backup missing")
	}
}

func TestPowerAdmissionFailsWhenAuditPublicationUnconfirmed(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	info, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	independent, err := witness.Initialize(ctx, filepath.Join(t.TempDir(), "external"), info.Instance, strings.Repeat("e", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer independent.Close()
	sink := &directAuditSink{store: independent, fp: strings.Repeat("e", 64), lost: true}
	destination := filepath.Join(t.TempDir(), "never-created")
	if _, err = s.PowerAdmission(ctx, sink, destination, time.Now().UTC()); err == nil {
		t.Fatal("lost audit acknowledgement passed admission")
	}
	if _, err = os.Stat(destination); !os.IsNotExist(err) {
		t.Fatal("failed admission touched the backup destination")
	}
}

func TestPowerAdmissionRefusesExistingDestinationAndInvalidClock(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	if _, err := s.PowerAdmission(ctx, nil, t.TempDir(), time.Now().UTC()); err == nil {
		t.Fatal("existing destination admitted")
	}
	if _, err := s.PowerAdmission(ctx, nil, filepath.Join(t.TempDir(), "fresh"), time.Date(1999, 1, 1, 0, 0, 0, 0, time.UTC)); err == nil {
		t.Fatal("invalid clock admitted")
	}
}
