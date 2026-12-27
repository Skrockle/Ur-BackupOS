package restic

import (
	"context"
	"fmt"
	"io"
	"maps"
	"path"
	"time"

	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/sourcemanifest"
	"ur-backupos/internal/state"
)

// manifestFilePrefix is the fixed launcher file name of a manifest snapshot;
// the execution ID follows. The directory of the launcher runtime is private
// to the agent host and never trusted beyond its base name.
const manifestFilePrefix = "source-manifest-"

// maxManifestBytes bounds one manifest stream: the header plus the maximum
// entry count at the average line size the launcher actually writes.
const maxManifestBytes = 1 << 30

func manifestAttribution(point Snapshot) (instance, policy, job, execution string, err error) {
	return backuptags.ParseManifest(point.Tags)
}

// manifestPath reports whether a manifest point backs up exactly one file with
// the fixed per-execution name.
func manifestPath(point Snapshot, execution string) bool {
	return len(point.Paths) == 1 && path.IsAbs(point.Paths[0]) && path.Clean(point.Paths[0]) == point.Paths[0] && path.Base(point.Paths[0]) == manifestFilePrefix+execution
}

// VerifiedAgentManifest is the completion owner's observation that the data
// point of one execution matches the launcher manifest snapshot of the same
// execution exactly. It is evidence for the resolving transaction, never a
// commit.
type VerifiedAgentManifest struct {
	Data     VerifiedAgentSnapshot
	Manifest VerifiedAgentSnapshot
	Entries  uint64
}

// Evidence converts the observation to the state admission input.
func (v VerifiedAgentManifest) Evidence() state.AgentManifestEvidence {
	return state.AgentManifestEvidence{ManifestSnapshotID: v.Manifest.SnapshotID, ManifestDigest: v.Manifest.SnapshotDigest, DataSnapshotID: v.Data.SnapshotID, DataDigest: v.Data.SnapshotDigest, Entries: v.Entries}
}

// findManifestPoint returns the single manifest snapshot of exactly this
// execution. A missing, duplicate, foreign-host or wrongly named manifest is
// uncertain or an identity failure, never adopted.
func findManifestPoint(instance string, b Binding, job, execution string, points []Snapshot, raw map[string]string) (VerifiedAgentSnapshot, Snapshot, error) {
	var found Snapshot
	matches := 0
	for _, point := range points {
		if !point.isManifest() {
			continue
		}
		identity, policy, pointJob, executionTag, e := manifestAttribution(point)
		if e != nil || identity != instance || policy != b.PolicyID || pointJob != job || executionTag != execution {
			continue
		}
		if point.Hostname != b.SourceID || !manifestPath(point, execution) {
			return VerifiedAgentSnapshot{}, Snapshot{}, ErrIdentity
		}
		matches++
		found = point
	}
	if matches == 0 {
		return VerifiedAgentSnapshot{}, Snapshot{}, fmt.Errorf("%w: %w", ErrNotCompleted, ErrUncertain)
	}
	if matches != 1 || raw[found.ID] == "" {
		return VerifiedAgentSnapshot{}, Snapshot{}, ErrUncertain
	}
	return VerifiedAgentSnapshot{SnapshotID: found.ID, SnapshotDigest: raw[found.ID]}, found, nil
}

// readManifestPoint dumps the single manifest file of one manifest point and
// decodes it strictly.
func (v *AgentCompletion) readManifestPoint(ctx context.Context, b Binding, password []byte, creds *s3Credentials, point Snapshot, execution string) (sourcemanifest.Binding, []sourcemanifest.Entry, error) {
	// A single backed-up file is stored as the only root node by its base name.
	name := path.Base(point.Paths[0])
	args := []string{"dump", "--archive", "tar", point.ID + ":/", "/" + name}
	if !validNativeDump(args) || name != manifestFilePrefix+execution {
		return sourcemanifest.Binding{}, nil, ErrIdentity
	}
	var header sourcemanifest.Binding
	var entries []sourcemanifest.Entry
	r, err := v.engine.invokeStream(ctx, b, password, creds, func(input io.Reader) error {
		// A selected single file is dumped as its raw content. The strict
		// reader rejects anything else, a directory archive included; the
		// bound makes an oversized stream fail instead of being truncated.
		limited := &io.LimitedReader{R: input, N: maxManifestBytes + 1}
		var e error
		header, entries, e = sourcemanifest.Read(limited)
		if e != nil || limited.N <= 0 {
			return ErrProtocol
		}
		return nil
	}, args...)
	if !r.Quiet {
		return sourcemanifest.Binding{}, nil, ErrUncertain
	}
	if err != nil {
		return sourcemanifest.Binding{}, nil, err
	}
	return header, entries, nil
}

// VerifyCompletion verifies, in one read-only pass, that the execution has
// exactly one data point and exactly one launcher manifest snapshot, that the
// manifest header is bound to this execution, the protected binding and the
// native repository, and that the data point matches the manifest exactly. It
// grants no commit authority: the resolving transaction admits the evidence.
func (v *AgentCompletion) VerifyCompletion(ctx context.Context, c state.Claim, closed bool) (VerifiedAgentManifest, error) {
	var result VerifiedAgentManifest
	verified, err := v.verify(ctx, c, closed, func(operation context.Context, b Binding, password []byte, creds *s3Credentials, data VerifiedAgentSnapshot) error {
		points, e := v.engine.snapshots(operation, b, password, creds)
		if e != nil {
			return e
		}
		raw, e := v.rawDigests(operation, b, password, creds)
		if e != nil || len(raw) != len(points) {
			return ErrUncertain
		}
		manifest, point, e := findManifestPoint(v.instance, b, c.ID, c.ExecutionID, points, raw)
		if e != nil {
			return e
		}
		if _, e = v.store.InspectClaim(operation, c, time.Now().UTC()); e != nil {
			return ErrUnavailable
		}
		header, expected, e := v.readManifestPoint(operation, b, password, creds, point, c.ExecutionID)
		if e != nil {
			return e
		}
		if header.Format != sourcemanifest.Format || header.Entries != uint64(len(expected)) || header.Instance != v.instance || header.JobID != c.ID || header.ExecutionID != c.ExecutionID || header.PolicyID != c.PolicyID || header.SourceID != b.SourceID || header.RepositoryID != b.RepositoryID || header.NativeRepositoryID != b.NativeRepositoryID {
			return ErrIdentity
		}
		if e = v.compareManifest(operation, c, b, password, creds, data, expected); e != nil {
			return e
		}
		current, e := v.engine.snapshots(operation, b, password, creds)
		after, re := v.rawDigests(operation, b, password, creds)
		if e != nil || re != nil || len(current) != len(points) || !maps.Equal(after, raw) {
			return ErrUncertain
		}
		result = VerifiedAgentManifest{Data: data, Manifest: manifest, Entries: uint64(len(expected))}
		return nil
	})
	if err != nil {
		return VerifiedAgentManifest{}, err
	}
	if result.Data != verified {
		return VerifiedAgentManifest{}, ErrUncertain
	}
	return result, nil
}
