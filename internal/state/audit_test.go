package state

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

// captureAuditSink observes batches passed to an in-process witness, not network bytes.
type captureAuditSink struct {
	*directAuditSink
	batches  [][]byte
	receipts []auditwire.Receipt
}

func (s *captureAuditSink) Publish(ctx context.Context, b auditwire.Batch) (auditwire.Receipt, error) {
	raw, err := json.Marshal(b)
	if err != nil {
		return auditwire.Receipt{}, err
	}
	s.batches = append(s.batches, raw)
	receipt, err := s.directAuditSink.Publish(ctx, b)
	if err == nil {
		s.receipts = append(s.receipts, receipt)
	}
	return receipt, err
}

func TestVaultMarkerAbsentFromPublishedAuditBatch(t *testing.T) {
	s, _, key := vaultFixture(t)
	defer s.Close()
	ctx := context.Background()
	marker := []byte("synthetic-published-vault-marker")
	if err := s.PutVaultSecret(ctx, LocalVaultCaller(), secretSpec(), 0, marker); err != nil {
		t.Fatal(err)
	}
	claim := mustClaim(t, s, time.Now().UTC())
	if err := s.UseJobSecret(ctx, claim, VaultReference{ID: "nas-password", Version: 1}, key, func(r io.Reader) error {
		got, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, marker) {
			return errors.New("secret fixture mismatch")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	events, err := s.VaultAudit(ctx, LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(events)
	containsSecret := func(data []byte) bool {
		return bytes.Contains(data, marker) || bytes.Contains(data, []byte(base64.StdEncoding.EncodeToString(marker)))
	}
	if err != nil || containsSecret(raw) {
		t.Fatal("marker in serialized local audit or encoding failed")
	}
	status, err := s.AuditStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	remoteDir := filepath.Join(t.TempDir(), "external")
	remote, err := witness.Initialize(ctx, remoteDir, status.Instance, strings.Repeat("a", 64))
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	sink := &captureAuditSink{directAuditSink: &directAuditSink{store: remote, fp: strings.Repeat("a", 64)}}
	if err := s.PublishAudit(ctx, sink); err != nil {
		t.Fatal(err)
	}
	if len(sink.batches) != 1 || len(sink.receipts) != 1 || containsSecret(sink.batches[0]) {
		t.Fatal("marker in published audit or missing batch")
	}
	var batch auditwire.Batch
	if err := json.Unmarshal(sink.batches[0], &batch); err != nil {
		t.Fatal(err)
	}
	stored, released := false, false
	for _, event := range batch.Vault {
		if event.Action == "secret.stored" && event.Accepted {
			stored = true
		}
		if event.Action == "secret.released" && event.Accepted {
			released = true
		}
	}
	if !stored || !released {
		t.Fatal("published batch lacks tested store/release events")
	}
	head, err := remote.Head(ctx)
	if err != nil || head.VaultThrough != int64(len(batch.Vault)) {
		t.Fatal("witness did not confirm published events")
	}
	digest, canonical, err := auditwire.Digest(batch)
	if err != nil || sink.receipts[0].Digest != digest || !bytes.Equal(canonical, sink.batches[0]) {
		t.Fatal("witness receipt does not bind observed batch")
	}
	if err := remote.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(remoteDir, "witness.db")+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var storedPayload []byte
	var storedDigest string
	if err := db.QueryRowContext(ctx, "SELECT payload, digest FROM records WHERE id=?", batch.ID).Scan(&storedPayload, &storedDigest); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(storedPayload, canonical) || storedDigest != digest || containsSecret(storedPayload) {
		t.Fatal("stored witness payload mismatch or marker present")
	}
	for _, contaminated := range [][]byte{append(append([]byte(nil), storedPayload...), marker...), append(append([]byte(nil), storedPayload...), []byte(base64.StdEncoding.EncodeToString(marker))...)} {
		if !containsSecret(contaminated) {
			t.Fatal("marker detection positive control failed")
		}
	}
}
