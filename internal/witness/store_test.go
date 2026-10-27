package witness

import (
	"context"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"ur-backupos/internal/auditwire"
)

func TestDurableReceiptReplayAndWriterFencing(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("native private storage unqualified")
	}
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "witness")
	instance := auditwire.NewID()
	writer := strings.Repeat("a", 64)
	s, err := Initialize(ctx, dir, instance, writer)
	if err != nil {
		t.Fatal(err)
	}
	b := auditwire.Batch{Format: 1, Instance: instance, ID: auditwire.NewID(), Epoch: 1, Vault: []auditwire.VaultEvent{{Sequence: 1, Occurred: time.Now().UTC(), Actor: "local-admin", Action: "vault.initialized", Accepted: true}}}
	first, err := s.Accept(ctx, writer, b)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.Accept(ctx, writer, b)
	if err != nil || first != replay {
		t.Fatal("receipt not idempotent", err)
	}
	b.Vault[0].Accepted = false
	if _, err = s.Accept(ctx, writer, b); err == nil {
		t.Fatal("changed replay accepted")
	}
	b.Vault[0].Accepted = true
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	head, err := s.Head(ctx)
	if err != nil || head.VaultThrough != 1 {
		t.Fatal("lost durable head", err)
	}
	req := auditwire.RecoveryRequest{Instance: instance, SourceEpoch: 1, RestoreID: auditwire.NewID(), Snapshot: strings.Repeat("b", 64), Admin: strings.Repeat("c", 64), Writer: strings.Repeat("d", 64)}
	grant, err := s.Recover(ctx, strings.Repeat("e", 64), req)
	if err != nil || grant.Epoch != 2 {
		t.Fatal("recovery fence", err)
	}
	if _, err = s.Accept(ctx, writer, b); err == nil {
		t.Fatal("old writer accepted")
	}
	again, err := s.Recover(ctx, strings.Repeat("e", 64), req)
	if err != nil || again != grant {
		t.Fatal("recovery replay", err)
	}
}
