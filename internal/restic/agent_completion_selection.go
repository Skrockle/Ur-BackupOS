package restic

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"path"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/state"
)

const (
	maxAgentSelectionEntries = 1024
	maxAgentSelectionBytes   = 64 << 20
	maxAgentSelectionNames   = 512 << 10
)

// AgentSelection is the exact, separately supplied expected contents of one
// execution. A status message or the backup itself cannot supply this value.
// This type describes input to an internal read-only verifier, not authority.
type AgentSelection struct {
	Format                                               int
	Instance, JobID, ExecutionID                         string
	PolicyID, SourceID, RepositoryID, NativeRepositoryID string
	Entries                                              []AgentSelectionEntry
}

// AgentSelectionEntry names a root-relative regular file, directory or link.
// The entry paths must be unique and list all non-root nodes, including parents.
type AgentSelectionEntry struct {
	Path, Kind, LinkTarget, ContentSHA256 string
	Size                                  uint64
}

// AgentSelectionVerification is ephemeral native evidence, not a commit or
// a certificate of independent provenance for the input expectation.
type AgentSelectionVerification struct {
	Snapshot        VerifiedAgentSnapshot
	SelectionDigest string
}

func checkedAgentSelection(expected AgentSelection) (AgentSelection, error) {
	if expected.Format != 1 || len(expected.Entries) == 0 || len(expected.Entries) > maxAgentSelectionEntries {
		return AgentSelection{}, ErrProtocol
	}
	entries := make(map[string]string, len(expected.Entries))
	var bytes uint64
	names := 0
	for _, row := range expected.Entries {
		if len(row.Path) > 4096 || len(row.LinkTarget) > 4096 {
			return AgentSelection{}, ErrProtocol
		}
		names += len(row.Path) + len(row.LinkTarget)
		if names > maxAgentSelectionNames || row.Path == "." || entries[row.Path] != "" {
			return AgentSelection{}, ErrProtocol
		}
		if _, err := literalpaths.CanonicalPaths([]string{row.Path}); err != nil {
			return AgentSelection{}, ErrProtocol
		}
		switch row.Kind {
		case "file":
			if row.Size > maxAgentSelectionBytes-bytes || row.LinkTarget != "" || !digestID(row.ContentSHA256) {
				return AgentSelection{}, ErrProtocol
			}
			bytes += row.Size
		case "dir":
			if row.Size != 0 || row.LinkTarget != "" || row.ContentSHA256 != "" {
				return AgentSelection{}, ErrProtocol
			}
		case "symlink":
			if row.Size != 0 || row.ContentSHA256 != "" || row.LinkTarget == "" || !utf8.ValidString(row.LinkTarget) || strings.ContainsRune(row.LinkTarget, 0) {
				return AgentSelection{}, ErrProtocol
			}
		default:
			return AgentSelection{}, ErrProtocol
		}
		entries[row.Path] = row.Kind
	}
	for name := range entries {
		if parent := path.Dir(name); parent != "." && entries[parent] != "dir" {
			return AgentSelection{}, ErrProtocol
		}
	}
	expected.Entries = append([]AgentSelectionEntry(nil), expected.Entries...)
	sort.Slice(expected.Entries, func(i, j int) bool { return expected.Entries[i].Path < expected.Entries[j].Path })
	return expected, nil
}

// VerifySelection compares against an expectation provided by a separate
// trusted owner; it never learns the expected files from the native point.
// There is not yet a production producer, endpoint or commit consumer.
func (v *AgentCompletion) VerifySelection(ctx context.Context, c state.Claim, expected AgentSelection) (AgentSelectionVerification, error) {
	var empty AgentSelectionVerification
	expected, err := checkedAgentSelection(expected)
	if err != nil {
		return empty, err
	}
	if expected.Instance != v.instance || expected.JobID != c.ID || expected.ExecutionID != c.ExecutionID || expected.PolicyID != c.PolicyID {
		return empty, ErrIdentity
	}
	// The binding map is immutable after Open. Reject foreign expectations
	// before verify can open the Vault or engine.
	binding, ok := v.bindings[c.PolicyID]
	if !ok || binding.RepositoryKind != "" && !s3Repository(binding) || expected.PolicyID != binding.PolicyID || expected.SourceID != binding.SourceID || expected.RepositoryID != binding.RepositoryID || expected.NativeRepositoryID != binding.NativeRepositoryID {
		return empty, ErrIdentity
	}
	verified, err := v.verify(ctx, c, false, func(operation context.Context, b Binding, password []byte, creds *s3Credentials, proof VerifiedAgentSnapshot) error {
		return v.compareSelection(operation, c, b, password, creds, proof.SnapshotID, expected.Entries)
	})
	if err != nil {
		return empty, err
	}
	return AgentSelectionVerification{Snapshot: verified, SelectionDigest: objectDigest(expected)}, nil
}

func (v *AgentCompletion) compareSelection(ctx context.Context, c state.Claim, b Binding, password []byte, creds *s3Credentials, snapshot string, entries []AgentSelectionEntry) error {
	args := []string{"dump", "--archive", "tar", snapshot + ":" + b.SourcePath, "/"}
	if b.SourcePath == "/" || !validNativeDump(args) {
		return ErrIdentity
	}
	current := func() bool {
		_, err := v.store.InspectClaim(ctx, c, time.Now().UTC())
		return err == nil && ctx.Err() == nil
	}
	catalog, err := loadNativeRestoreCatalog(ctx, b.SourcePath, snapshot, func(kind, id string) ([]byte, error) {
		if !current() {
			return nil, ErrUnavailable
		}
		r, err := v.engine.invoke(ctx, b, password, creds, time.Time{}, "cat", kind, id)
		if !r.Quiet {
			return nil, ErrUncertain
		}
		return r.Stdout, err
	})
	if err != nil {
		return err
	}
	if len(catalog.Entries) != len(entries) {
		return ErrIdentity
	}
	digests := make(map[string]string, catalog.Files)
	for _, row := range entries {
		node, found := catalog.Entries[row.Path]
		if !found || node.Type != row.Kind || node.Size != row.Size {
			return ErrIdentity
		}
		if node.Type == "symlink" {
			target := node.LinkTarget
			if node.LinkTargetRaw != nil {
				target = string(node.LinkTargetRaw)
			}
			if target != row.LinkTarget {
				return ErrIdentity
			}
		}
		if node.Type == "file" {
			digests[row.Path] = row.ContentSHA256
		}
	}
	if !current() {
		return ErrUnavailable
	}
	mismatch := false
	r, err := v.engine.invokeStream(ctx, b, password, creds, func(input io.Reader) error {
		_, err := compareRestoreTar(ctx, input, catalog, func(name string, _ nativeTreeNode, data io.Reader) (string, error) {
			h := sha256.New()
			if _, err := io.Copy(h, data); err != nil {
				return "", ErrEngine
			}
			digest := hex.EncodeToString(h.Sum(nil))
			mismatch = mismatch || digest != digests[name]
			return digest, nil
		})
		return err
	}, args...)
	if !r.Quiet {
		return ErrUncertain
	}
	if err != nil {
		return err
	}
	if !current() {
		return ErrUnavailable
	}
	if mismatch {
		return ErrIdentity
	}
	return nil
}
