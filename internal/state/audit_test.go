package state

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"ur-backupos/internal/auditwire"
	"ur-backupos/internal/witness"
)

type directAuditSink struct {
	store *witness.Store
	fp    string
	lost  bool
}

func (s *directAuditSink) Fingerprint() string                              { return s.fp }
func (s *directAuditSink) Head(ctx context.Context) (auditwire.Head, error) { return s.store.Head(ctx) }
func (s *directAuditSink) Publish(ctx context.Context, b auditwire.Batch) (auditwire.Receipt, error) {
	r, e := s.store.Accept(ctx, s.fp, b)
	if e == nil && s.lost {
		s.lost = false
		return r, errors.New("simulated lost acknowledgement")
	}
	return r, e
}
func TestAuditLostAcknowledgementAndSequenceAnchor(t *testing.T) {
	s, dir, _ := vaultFixture(t)
	ctx := context.Background()
	status, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	independent, err := witness.Initialize(ctx, filepath.Join(t.TempDir(), "external"), status.Instance, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer independent.Close()
	sink := &directAuditSink{store: independent, fp: strings.Repeat("a", 64), lost: true}
	if err = s.PublishAudit(ctx, sink); err == nil {
		t.Fatal("lost reply confirmed local rotation")
	}
	var count int
	if err = s.db.QueryRow("SELECT count(*) FROM vault_events").Scan(&count); err != nil || count != 1 {
		t.Fatal("unconfirmed local data deleted", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.PublishAudit(ctx, sink); err != nil {
		t.Fatal("durable retry", err)
	}
	if err = s.PutVaultSecret(ctx, LocalVaultCaller(), secretSpec(), 0, []byte("synthetic-audit-marker")); err != nil {
		t.Fatal(err)
	}
	if err = s.PublishAudit(ctx, sink); err != nil {
		t.Fatal(err)
	}
	head, err := independent.Head(ctx)
	if err != nil || head.VaultThrough != 2 {
		t.Fatal("sequence restarted after rotation", err)
	}
}

func TestPendingAuditCorruptionCannotReplaceActualEvents(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	b, err := s.prepareAudit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b.Vault[0].Accepted = false
	raw, _ := json.Marshal(b)
	if _, err = s.db.Exec("UPDATE audit_pending SET payload=?", raw); err != nil {
		t.Fatal(err)
	}
	remote, err := witness.Initialize(ctx, filepath.Join(t.TempDir(), "independent"), b.Instance, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	sink := &directAuditSink{store: remote, fp: strings.Repeat("a", 64)}
	if err = s.PublishAudit(ctx, sink); err == nil {
		t.Fatal("corrupt pending payload replaced actual ledger")
	}
	head, err := remote.Head(ctx)
	if err != nil || head.VaultThrough != 0 {
		t.Fatal("unverified record was sent", err)
	}
}

func TestAuditRollbackWithEmptyBufferCannotPassLiveHead(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	info, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := witness.Initialize(ctx, filepath.Join(t.TempDir(), "remote"), info.Instance, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	sink := &directAuditSink{store: remote, fp: strings.Repeat("a", 64)}
	if err = s.PublishAudit(ctx, sink); err != nil {
		t.Fatal(err)
	}
	oldPath := filepath.Join(t.TempDir(), "old")
	if err = s.Backup(ctx, oldPath); err != nil {
		t.Fatal(err)
	}
	if err = s.PutVaultSecret(ctx, LocalVaultCaller(), secretSpec(), 0, []byte("synthetic-new-event")); err != nil {
		t.Fatal(err)
	}
	if err = s.PublishAudit(ctx, sink); err != nil {
		t.Fatal(err)
	}
	old, err := Open(ctx, oldPath)
	if err != nil {
		t.Fatal(err)
	}
	defer old.Close()
	if err = old.PublishAudit(ctx, sink); err == nil {
		t.Fatal("empty rolled-back buffer accepted current remote head")
	}
}
