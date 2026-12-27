package restic

import (
	"context"
	"path/filepath"
	"time"

	"ur-backupos/internal/state"
)

// loadRestoreCatalog is shared by preflight, target-content verification and
// scheduled catalog jobs.
// Only the fixed authenticated snapshot/root and bounded native tree IDs enter
// the engine. live keeps the owning destination/inspection binding current.
func (a *Adapter) loadRestoreCatalog(ctx context.Context, claim state.Claim, b Binding, point QualifiedRestorePoint, password []byte, creds *s3Credentials, live func() bool) (*restoreCatalog, error) {
	load := func(kind, selector string) ([]byte, error) {
		if _, err := a.config.Store.InspectClaim(ctx, claim, time.Now().UTC()); err != nil || ctx.Err() != nil || !live() {
			return nil, ErrUnavailable
		}
		native, err := a.engine.invoke(ctx, b, password, creds, time.Time{}, "cat", kind, selector)
		if !native.Quiet {
			a.fenceRestore(claim.ExecutionID)
			return nil, ErrUncertain
		}
		if err != nil {
			return nil, err
		}
		return native.Stdout, nil
	}
	return loadOwnedRestoreCatalog(ctx, b.SourcePath, point.SnapshotID(), b.ServiceOwner, load)
}

func loadNativeRestoreCatalog(ctx context.Context, source, snapshotID string, load func(kind, selector string) ([]byte, error)) (*restoreCatalog, error) {
	return loadOwnedRestoreCatalog(ctx, source, snapshotID, false, load)
}

func loadOwnedRestoreCatalog(ctx context.Context, source, snapshotID string, serviceOwner bool, load func(kind, selector string) ([]byte, error)) (*restoreCatalog, error) {
	raw, err := load("tree", snapshotID+":"+filepath.Dir(source))
	if err != nil {
		return nil, err
	}
	nodes, err := parseNativeTree(raw)
	if err != nil {
		return nil, err
	}
	for _, root := range nodes {
		if root.Name == filepath.Base(source) {
			return buildOwnedRestoreCatalog(ctx, root, serviceOwner, func(id string) ([]byte, error) { return load("blob", id) })
		}
	}
	return nil, ErrIdentity
}
