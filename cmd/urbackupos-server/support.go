package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"path/filepath"

	"ur-backupos/internal/state"
)

// The support boundary is a fixed allowlist, not a serialized AuditInfo.
type supportSummary struct {
	Format             int   `json:"format"`
	StateSchema        int   `json:"state_schema"`
	VaultEventsUsed    int64 `json:"vault_events_used"`
	IdentityEventsUsed int64 `json:"identity_events_used"`
	AuditReceiptsUsed  int64 `json:"audit_receipts_used"`
	QuotaAlarm         bool  `json:"quota_alarm"`
	PublicationPending bool  `json:"publication_pending"`
	WitnessRequired    bool  `json:"witness_required"`
}

func runSupportSummary(ctx context.Context, args []string, out io.Writer) error {
	flags := flag.NewFlagSet("support-summary", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	invalidArgs := errors.New("invalid support summary arguments")
	var dir string
	flags.Func("dir", "absolute private offline state directory", func(value string) error {
		if dir != "" || !filepath.IsAbs(value) {
			return invalidArgs
		}
		dir = value
		return nil
	})
	if flags.Parse(args) != nil || flags.NArg() != 0 || dir == "" {
		return invalidArgs
	}
	store, err := state.OpenInspection(ctx, dir)
	if err != nil {
		return errors.New("support summary state unavailable")
	}
	audit, inspectErr := store.AuditStatus(ctx)
	closeErr := store.Close()
	if inspectErr != nil || closeErr != nil || ctx.Err() != nil {
		return errors.New("support summary state inspection failed")
	}
	report := supportSummary{
		Format: 1, StateSchema: state.SchemaVersion,
		VaultEventsUsed: audit.VaultEventsUsed, IdentityEventsUsed: audit.IdentityEventsUsed,
		AuditReceiptsUsed: audit.AuditReceiptsUsed, QuotaAlarm: audit.QuotaAlarm,
		PublicationPending: audit.PublicationPending, WitnessRequired: audit.WitnessRequired,
	}
	if err := json.NewEncoder(out).Encode(report); err != nil {
		return errors.New("support summary output failed")
	}
	return nil
}
