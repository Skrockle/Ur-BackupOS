package restic

import (
	"context"
	"fmt"
	"time"

	"ur-backupos/internal/sourcemanifest"
	"ur-backupos/internal/state"
)

// manifestEntries projects an authenticated native catalog onto the structural
// manifest model. Only kinds the manifest qualifies are accepted; the catalog
// validator already refuses every other node type.
func manifestEntries(c *restoreCatalog) ([]sourcemanifest.Entry, error) {
	if c == nil {
		return nil, ErrProtocol
	}
	entries := make([]sourcemanifest.Entry, 0, len(c.Entries))
	for name, node := range c.Entries {
		e := sourcemanifest.Entry{Path: name, Kind: node.Type}
		switch node.Type {
		case "file":
			e.Size = node.Size
		case "dir":
		case "symlink":
			e.LinkTarget = node.LinkTarget
			if node.LinkTargetRaw != nil {
				e.LinkTarget = string(node.LinkTargetRaw)
			}
		default:
			return nil, ErrProtocol
		}
		entries = append(entries, e)
	}
	return entries, nil
}

// savedEntries reads the saved tree of one point. The manifest holds no modes:
// setuid, setgid and sticky bits are accepted where the restore clears them.
func savedEntries(ctx context.Context, b Binding, snapshot string, load func(kind, id string) ([]byte, error)) ([]sourcemanifest.Entry, error) {
	catalog, err := loadOwnedRestoreCatalog(ctx, b.SourcePath, snapshot, b.ServiceOwner, load)
	if err != nil {
		return nil, err
	}
	return manifestEntries(catalog)
}

// VerifyManifest compares the execution's verified data point exactly against
// a structural manifest from the source launcher. It is read-only native
// evidence for the completion owner, never a commit, and it does not learn the
// expectation from the point itself.
func (v *AgentCompletion) VerifyManifest(ctx context.Context, c state.Claim, manifest sourcemanifest.Binding, expected []sourcemanifest.Entry) (VerifiedAgentSnapshot, error) {
	var empty VerifiedAgentSnapshot
	if manifest.Format != sourcemanifest.Format || manifest.Entries != uint64(len(expected)) || manifest.Instance != v.instance || manifest.JobID != c.ID || manifest.ExecutionID != c.ExecutionID || manifest.PolicyID != c.PolicyID {
		return empty, ErrIdentity
	}
	binding, ok := v.bindings[c.PolicyID]
	if !ok || binding.RepositoryKind != "" && !s3Repository(binding) || manifest.SourceID != binding.SourceID || manifest.RepositoryID != binding.RepositoryID || manifest.NativeRepositoryID != binding.NativeRepositoryID {
		return empty, ErrIdentity
	}
	return v.verify(ctx, c, false, func(operation context.Context, b Binding, password []byte, creds *s3Credentials, proof VerifiedAgentSnapshot) error {
		return v.compareManifest(operation, c, b, password, creds, proof, expected)
	})
}

// compareManifest reads the authenticated native catalog of the verified data
// point and compares it exactly against the expected manifest entries.
func (v *AgentCompletion) compareManifest(operation context.Context, c state.Claim, b Binding, password []byte, creds *s3Credentials, proof VerifiedAgentSnapshot, expected []sourcemanifest.Entry) error {
	current := func() bool {
		_, err := v.store.InspectClaim(operation, c, time.Now().UTC())
		return err == nil && operation.Err() == nil
	}
	actual, err := savedEntries(operation, b, proof.SnapshotID, func(kind, id string) ([]byte, error) {
		if !current() {
			return nil, ErrUnavailable
		}
		r, err := v.engine.invoke(operation, b, password, creds, time.Time{}, "cat", kind, id)
		if !r.Quiet {
			return nil, ErrUncertain
		}
		return r.Stdout, err
	})
	if err != nil {
		return err
	}
	if sourcemanifest.Compare(expected, actual) != nil {
		return fmt.Errorf("%w: %w", ErrNotCompleted, ErrIdentity)
	}
	if !current() {
		return ErrUnavailable
	}
	return nil
}
