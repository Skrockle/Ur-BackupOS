package restic

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/privatefs"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/state"
)

type Binding struct {
	PolicyID               string               `json:"policy_id"`
	SourceID               string               `json:"source_id"`
	RepositoryID           string               `json:"repository_id"`
	NativeRepositoryID     string               `json:"native_repository_id"`
	NativeConfigSHA256     string               `json:"native_config_sha256"`
	SourcePath             string               `json:"source_path"`
	RepositoryPath         string               `json:"repository_path"`
	RepositoryKind         string               `json:"repository_kind,omitempty"`
	RepositoryURL          string               `json:"repository_url,omitempty"`
	CACertPath             string               `json:"ca_cert_path,omitempty"`
	Password               state.VaultReference `json:"password"`
	SourceProfileDirectory string               `json:"source_profile_directory,omitempty"`
	SourceProfileSHA256    string               `json:"source_profile_sha256,omitempty"`
	// RestoreOnly marks a binding that contributes restore capability only: it
	// never claims or executes backup/archive/prune/catalog work of its policy,
	// requires no local source or source profile and reuses the existing restore
	// owner and destinations. SourcePath is the native restore prefix
	// (<snapshot>:<path>), not a local worker root.
	RestoreOnly bool `json:"restore_only,omitempty"`
	// ServiceOwner lets restored files of another computer belong to the
	// service user. Only a restore-only binding may ask for it, and the pinned
	// launcher must know it: the runtime manifest fixes both together.
	// The completion check of the same plan reads its points by the same rule.
	ServiceOwner bool `json:"service_owner,omitempty"`
	// S3 repository binding (RepositoryKind "s3"): the pinned TLS endpoint,
	// the per-source append-only bucket and the repository prefix inside it.
	// The repository format stays pinned by NativeRepositoryID and the
	// engine's version-2 identity check. Credentials never appear in the
	// manifest: they are opaque vault references, resolved only at runtime.
	Endpoint    string                `json:"s3_endpoint,omitempty"`
	Bucket      string                `json:"s3_bucket,omitempty"`
	Prefix      string                `json:"s3_prefix,omitempty"`
	S3AccessKey *state.VaultReference `json:"s3_access_key,omitempty"`
	S3SecretKey *state.VaultReference `json:"s3_secret_key,omitempty"`
	// The optional object-lock contract from the target contract (REQ-RET-001,
	// SEC-013): when present, the adapter provisions the bucket with the lock
	// at initialization and verifies the protection fail-closed. The S3 Days
	// unit is days: Days=1 maps to the 24-h native retention window.
	S3ObjectLock *S3ObjectLockContract `json:"s3_object_lock,omitempty"`
}

// restRepository reports whether the binding addresses the repository through
// the pinned REST server rather than the local repository path.
func restRepository(b Binding) bool { return b.RepositoryKind == "rest" }

// s3Repository reports whether the binding addresses the repository through
// the pinned S3 endpoint rather than the local repository path.
func s3Repository(b Binding) bool { return b.RepositoryKind == "s3" }

// networkRepository reports whether the binding addresses a repository over
// the network; the local repository path checks do not apply.
func networkRepository(b Binding) bool { return restRepository(b) || s3Repository(b) }

// s3EndpointValid enforces the pinned TLS endpoint form: https is mandatory
// (SEC-004), and credentials or a path never appear at the endpoint — the
// repository address is s3:https://host[:port]/bucket[/prefix].
func s3EndpointValid(endpoint string) bool {
	rest, ok := strings.CutPrefix(endpoint, "https://")
	if !ok || rest == "" {
		return false
	}
	return !strings.ContainsAny(rest, "@/ \t\r\n\x00")
}

// s3BucketValid enforces the per-source bucket name: one append-only bucket
// per source, named like an S3 bucket (3-63 lowercase/dash characters).
func s3BucketValid(bucket string) bool {
	if len(bucket) < 3 || len(bucket) > 63 || bucket[0] == '-' || bucket[len(bucket)-1] == '-' {
		return false
	}
	for _, r := range bucket {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' {
			continue
		}
		return false
	}
	return true
}

// s3PrefixValid accepts an optional repository prefix inside the bucket: a
// clean relative path without traversal, dot segments or control characters.
func s3PrefixValid(prefix string) bool {
	if prefix == "" {
		return true
	}
	if strings.HasPrefix(prefix, "/") || strings.HasSuffix(prefix, "/") || strings.ContainsAny(prefix, "\\\x00\r\n") {
		return false
	}
	for _, segment := range strings.Split(prefix, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// validS3Binding checks the shape of one pinned S3 repository address and its
// credential references.
func validS3Binding(b Binding) bool {
	for _, ref := range []*state.VaultReference{b.S3AccessKey, b.S3SecretKey} {
		if ref == nil || !identifiers.Valid(ref.ID) || ref.Version < 1 || ref.Version > 32 {
			return false
		}
	}
	return s3Repository(b) && s3EndpointValid(b.Endpoint) && s3BucketValid(b.Bucket) && s3PrefixValid(b.Prefix) && filepath.IsAbs(b.CACertPath) && filepath.Clean(b.CACertPath) == b.CACertPath && (b.S3ObjectLock == nil || s3ObjectLockContractValid(*b.S3ObjectLock))
}

// boundSecret reports whether the vault holds the referenced secret for
// exactly this source, repository and purpose.
func boundSecret(secrets []state.VaultSecret, b Binding, ref state.VaultReference, purpose string) bool {
	for _, s := range secrets {
		if s.ID == ref.ID && s.SourceID == b.SourceID && s.RepositoryID == b.RepositoryID && s.Purpose == purpose && s.Version >= ref.Version {
			return true
		}
	}
	return false
}

// S3ObjectLockContract is the per-source bucket protection contract from the
// immutable binding (REQ-RET-001, SEC-013): the qualified COMPLIANCE mode with
// the retention window in days. GOVERNANCE is rejected (bypassable,
// nachgewiesen); the S3 Days unit is days.
type S3ObjectLockContract struct {
	Mode string `json:"mode,omitempty"`
	Days int    `json:"days,omitempty"`
}

// s3ObjectLockContractValid enforces the qualified protection contract: the
// COMPLIANCE mode and a retention window of at least one day.
func s3ObjectLockContractValid(c S3ObjectLockContract) bool {
	return c.Mode == "COMPLIANCE" && c.Days >= 1 && c.Days <= 3650
}

type Config struct {
	Store                                   *state.Store
	Binary, RuntimeDirectory, VaultIdentity string
	Bindings                                []Binding
	RestoreTargets                          bool
	RestoreJobs                             bool
	CatalogJobs                             bool
	PruneJobs                               bool
	RestoreLiteralV2                        bool
	RestoreDestinations                     []restorebinding.Binding
	// AgentsGated promises that computers reach the repositories only through
	// a gate that shuts an execution out before it admits the next one.
	AgentsGated   bool
	SourceProcess *SourceProcessConfig
}
type runtimeManifest struct {
	AuthorityEpoch      int64                   `json:"authority_epoch"`
	EngineVersion       string                  `json:"engine_version"`
	EngineDigest        string                  `json:"engine_digest"`
	Format              int                     `json:"format"`
	Instance            string                  `json:"instance"`
	Bindings            []Binding               `json:"bindings"`
	SourceProcess       *SourceProcessConfig    `json:"source_process,omitempty"`
	RestoreTargets      bool                    `json:"restore_targets,omitempty"`
	RestoreDestinations []restoreDestinationPin `json:"restore_destinations,omitempty"`
	RestoreJobs         bool                    `json:"restore_jobs,omitempty"`
	CatalogJobs         bool                    `json:"catalog_jobs,omitempty"`
	PruneJobs           bool                    `json:"prune_jobs,omitempty"`
	RestoreLiteralV2    bool                    `json:"restore_literal_v2,omitempty"`
}

func privateDirectory(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == string(filepath.Separator) {
		return ErrUnavailable
	}
	canonical, err := filepath.EvalSymlinks(path)
	if err != nil || canonical != path {
		return ErrUnavailable
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || !privatefs.PrivateOwned(info) {
		return ErrUnavailable
	}
	if _, err = privatefs.Destination(filepath.Join(path, "checked-leaf")); err != nil {
		return ErrUnavailable
	}
	return nil
}
func contained(a, b string) bool {
	rel, err := filepath.Rel(a, b)
	return err == nil && (rel == "." || rel != ".." && !isParentRelative(rel))
}
func isParentRelative(rel string) bool {
	return len(rel) >= 3 && rel[:3] == ".."+string(filepath.Separator)
}
func validateConfig(ctx context.Context, c Config, create bool) (runtimeManifest, error) {
	if c.Store == nil || len(c.Bindings) < 1 || len(c.Bindings) > 32 {
		return runtimeManifest{}, ErrUnavailable
	}
	if !filepath.IsAbs(c.RuntimeDirectory) || filepath.Clean(c.RuntimeDirectory) != c.RuntimeDirectory || contained(c.Store.Directory(), c.RuntimeDirectory) || contained(c.RuntimeDirectory, c.Store.Directory()) || contained(c.RuntimeDirectory, c.VaultIdentity) {
		return runtimeManifest{}, ErrIdentity
	}
	keyFile, err := privatefs.OpenPrivate(c.VaultIdentity, 128)
	if err != nil {
		return runtimeManifest{}, ErrUnavailable
	}
	keyFile.Close()
	info, err := c.Store.AuditStatus(ctx)
	if err != nil || !randomID(info.Instance) {
		return runtimeManifest{}, ErrUnavailable
	}
	pending, err := c.Store.VaultRecoveryPending(ctx)
	if err != nil || pending {
		return runtimeManifest{}, ErrUnavailable
	}
	snapshot, err := c.Store.Snapshot(ctx)
	if err != nil {
		return runtimeManifest{}, err
	}
	secrets, err := c.Store.ListVault(ctx, state.LocalVaultCaller())
	if err != nil {
		return runtimeManifest{}, err
	}
	out := runtimeManifest{AuthorityEpoch: info.Epoch, EngineVersion: Version, EngineDigest: LinuxAMD64Digest, Format: 1, RestoreTargets: c.RestoreTargets, RestoreJobs: c.RestoreJobs, CatalogJobs: c.CatalogJobs, PruneJobs: c.PruneJobs, RestoreLiteralV2: c.RestoreLiteralV2, Instance: info.Instance, Bindings: append([]Binding(nil), c.Bindings...)}
	if c.SourceProcess != nil {
		copy := *c.SourceProcess
		out.SourceProcess = &copy
		if validateSourceConfig(c) != nil {
			return runtimeManifest{}, ErrUnavailable
		}
	}
	sort.Slice(out.Bindings, func(i, j int) bool { return out.Bindings[i].PolicyID < out.Bindings[j].PolicyID })
	seen := map[string]bool{}
	for _, b := range out.Bindings {
		// The repository backend is fail-closed: only the local path model, the
		// pinned REST backend and the S3 backend are qualified; an unknown
		// RepositoryKind never silently degrades to the local repository path.
		if b.RepositoryKind != "" && b.RepositoryKind != "rest" && b.RepositoryKind != "s3" {
			return runtimeManifest{}, ErrUnavailable
		}
		if !identifiers.Valid(b.PolicyID) || !identifiers.Valid(b.SourceID) || !identifiers.Valid(b.RepositoryID) || !digestID(b.NativeRepositoryID) || !digestID(b.NativeConfigSHA256) || !identifiers.Valid(b.Password.ID) || b.Password.Version < 1 || b.Password.Version > 32 || seen[b.PolicyID] || seen["repo:"+b.RepositoryID] || seen["source:"+b.SourceID] {
			return runtimeManifest{}, ErrUnavailable
		}
		if s3Repository(b) && (b.S3AccessKey == nil || b.S3SecretKey == nil || !identifiers.Valid(b.S3AccessKey.ID) || b.S3AccessKey.Version < 1 || b.S3AccessKey.Version > 32 || !identifiers.Valid(b.S3SecretKey.ID) || b.S3SecretKey.Version < 1 || b.S3SecretKey.Version > 32) {
			return runtimeManifest{}, ErrIdentity
		}
		// The per-source scoping binds one append-only bucket to one source:
		// two S3 bindings sharing a bucket would merge two sources into one
		// append-only scope and are rejected.
		if s3Repository(b) && seen["bucket:"+b.Bucket] {
			return runtimeManifest{}, ErrUnavailable
		}
		if c.SourceProcess == nil || b.RestoreOnly {
			if b.SourceProfileDirectory != "" || b.SourceProfileSHA256 != "" {
				return runtimeManifest{}, ErrUnavailable
			}
		} else if !digestID(b.SourceProfileSHA256) || b.SourceProfileDirectory == "" {
			return runtimeManifest{}, ErrUnavailable
		}
		seen[b.PolicyID] = true
		seen["repo:"+b.RepositoryID] = true
		seen["source:"+b.SourceID] = true
		if s3Repository(b) {
			seen["bucket:"+b.Bucket] = true
		}
		deferredSource := !create && c.SourceProcess != nil
		if s3Repository(b) {
			// TLS is mandatory for the S3 backend (SEC-004): the pinned https
			// endpoint, the per-source append-only bucket, the repository
			// prefix and the CA that verifies the endpoint are all part of the
			// immutable binding.
			if !s3EndpointValid(b.Endpoint) || !s3BucketValid(b.Bucket) || !s3PrefixValid(b.Prefix) || b.CACertPath == "" || !filepath.IsAbs(b.CACertPath) || filepath.Clean(b.CACertPath) != b.CACertPath {
				return runtimeManifest{}, ErrIdentity
			}
		} else if restRepository(b) && (b.RepositoryURL == "" || b.CACertPath == "" || !filepath.IsAbs(b.CACertPath) || filepath.Clean(b.CACertPath) != b.CACertPath) {
			return runtimeManifest{}, ErrIdentity
		}
		if !s3Repository(b) && b.S3ObjectLock != nil {
			// The object-lock contract belongs to the S3 backend: a contract on
			// any other repository model is rejected fail-closed.
			return runtimeManifest{}, ErrUnavailable
		}
		if s3Repository(b) && b.S3ObjectLock != nil && !s3ObjectLockContractValid(*b.S3ObjectLock) {
			return runtimeManifest{}, ErrIdentity
		}
		if !filepath.IsAbs(b.SourcePath) || filepath.Clean(b.SourcePath) != b.SourcePath || b.SourcePath == string(filepath.Separator) {
			return runtimeManifest{}, ErrUnavailable
		}
		// A restore-only binding contributes restore capability only: it needs
		// the existing restore profile, a local or an S3 repository (the REST
		// backend is not qualified for restores) and must not carry a source
		// profile. Its SourcePath is the native restore prefix of the client
		// source, never a local worker root.
		if b.ServiceOwner && !b.RestoreOnly {
			return runtimeManifest{}, ErrUnavailable
		}
		if b.RestoreOnly && (restRepository(b) || !c.RestoreTargets || !c.RestoreJobs || c.SourceProcess == nil || b.SourceProfileDirectory != "" || b.SourceProfileSHA256 != "") {
			return runtimeManifest{}, ErrUnavailable
		}
		if b.RestoreOnly {
			if !networkRepository(b) && privateDirectory(b.RepositoryPath) != nil || verifyConfig(b) != nil {
				return runtimeManifest{}, ErrUnavailable
			}
		} else {
			if !deferredSource && privateDirectory(b.SourcePath) != nil || !networkRepository(b) && privateDirectory(b.RepositoryPath) != nil || verifyConfig(b) != nil {
				return runtimeManifest{}, ErrUnavailable
			}
			if contained(b.SourcePath, c.VaultIdentity) || contained(b.SourcePath, c.Store.Directory()) || contained(c.Store.Directory(), b.SourcePath) {
				return runtimeManifest{}, ErrIdentity
			}
		}
		if !networkRepository(b) && (contained(b.RepositoryPath, c.VaultIdentity) || contained(b.RepositoryPath, c.Store.Directory()) || contained(c.Store.Directory(), b.RepositoryPath)) {
			return runtimeManifest{}, ErrIdentity
		}
		for _, p := range bindingPaths(b) {
			if contained(p, c.RuntimeDirectory) || contained(c.RuntimeDirectory, p) {
				return runtimeManifest{}, ErrUnavailable
			}
		}
		if c.SourceProcess != nil {
			for _, path := range bindingPaths(b) {
				if contained(path, c.SourceProcess.ScratchDirectory) || contained(c.SourceProcess.ScratchDirectory, path) {
					return runtimeManifest{}, ErrUnavailable
				}
			}
		}
		if !b.RestoreOnly && !networkRepository(b) && (contained(b.SourcePath, b.RepositoryPath) || contained(b.RepositoryPath, b.SourcePath)) {
			return runtimeManifest{}, ErrUnavailable
		}
		found := false
		for _, p := range snapshot.Policies {
			if p.ID == b.PolicyID && p.SourceID == b.SourceID && p.TargetID == b.RepositoryID {
				found = true
			}
		}
		if !found {
			return runtimeManifest{}, ErrIdentity
		}
		found = false
		for _, s := range secrets {
			if s.ID == b.Password.ID && s.SourceID == b.SourceID && s.RepositoryID == b.RepositoryID && s.Purpose == "restic-password" && s.Version >= b.Password.Version {
				found = true
			}
		}
		if !found {
			return runtimeManifest{}, ErrIdentity
		}
		if s3Repository(b) {
			// The RustFS credentials run as opaque vault bindings (SEC-008):
			// both references must resolve inside the vault with the matching
			// source, repository and purpose before the binding is accepted.
			for _, credential := range []struct {
				ref     state.VaultReference
				purpose string
			}{{*b.S3AccessKey, "s3-access-key"}, {*b.S3SecretKey, "s3-secret-key"}} {
				present := false
				for _, s := range secrets {
					if s.ID == credential.ref.ID && s.SourceID == b.SourceID && s.RepositoryID == b.RepositoryID && s.Purpose == credential.purpose && s.Version >= credential.ref.Version {
						present = true
					}
				}
				if !present {
					return runtimeManifest{}, ErrIdentity
				}
			}
		}
	}
	for i, a := range out.Bindings {
		for _, b := range out.Bindings[i+1:] {
			// Network bindings carry no repository path; only the local model
			// contributes one to the overlap check.
			for _, ap := range bindingPaths(a) {
				for _, bp := range bindingPaths(b) {
					if contained(ap, bp) || contained(bp, ap) {
						return runtimeManifest{}, ErrIdentity
					}
				}
			}
		}
	}
	if out.RestoreDestinations, err = restoreDestinationPins(c); err != nil {
		return runtimeManifest{}, err
	}
	return out, nil
}

// bindingPaths lists the filesystem paths a binding protects: the source and,
// for the local model, the repository directory. Network repositories carry no
// local path.
func bindingPaths(b Binding) []string {
	// A restore-only binding's SourcePath is the client source path recorded in
	// the native restore prefix; it is not an appliance path and takes part in
	// no worker-root or overlap check.
	paths := []string{}
	if !b.RestoreOnly {
		paths = append(paths, b.SourcePath)
	}
	if !networkRepository(b) {
		paths = append(paths, b.RepositoryPath)
	}
	return paths
}

func openRuntime(c Config, manifest runtimeManifest, create bool) (*os.Root, *os.File, error) {
	path, err := privatefs.Destination(c.RuntimeDirectory)
	if err != nil || path != c.RuntimeDirectory {
		return nil, nil, ErrUnavailable
	}
	if create {
		if err = os.Mkdir(path, 0o700); err != nil {
			return nil, nil, ErrUnavailable
		}
		data, err := json.Marshal(manifest)
		if err != nil {
			return nil, nil, err
		}
		if err = privatefs.CreateBundle(filepath.Join(path, "config"), "restic-runtime-v1", map[string][]byte{"binding.json": data}); err != nil {
			return nil, nil, err
		}
		for _, name := range []string{"operations", "tmp"} {
			if err = os.Mkdir(filepath.Join(path, name), 0o700); err != nil {
				return nil, nil, err
			}
		}
		if c.CatalogJobs {
			if err = os.Mkdir(filepath.Join(path, "catalogs"), 0700); err != nil {
				return nil, nil, err
			}
		}
		if c.PruneJobs {
			if err = os.Mkdir(filepath.Join(path, "prune-operations"), 0700); err != nil {
				return nil, nil, err
			}
		}
		if err = privatefs.SyncDirectory(path); err != nil {
			return nil, nil, err
		}
	}
	if err = privateDirectory(path); err != nil {
		return nil, nil, err
	}
	bundle, err := privatefs.ReadBundle(filepath.Join(path, "config"), "restic-runtime-v1", []string{"binding.json"})
	if err != nil {
		return nil, nil, err
	}
	expected, err := json.Marshal(manifest)
	if err != nil || !reflect.DeepEqual(bundle["binding.json"], expected) {
		return nil, nil, errors.New("native runtime binding changed")
	}
	for _, name := range []string{"operations", "tmp"} {
		if privateDirectory(filepath.Join(path, name)) != nil {
			return nil, nil, ErrUnavailable
		}
	}
	if c.CatalogJobs && privateDirectory(filepath.Join(path, "catalogs")) != nil {
		return nil, nil, ErrUnavailable
	}
	if c.PruneJobs && privateDirectory(filepath.Join(path, "prune-operations")) != nil {
		return nil, nil, ErrUnavailable
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, nil, err
	}
	guard, err := privatefs.Lock(root, "process.lock")
	if err != nil {
		root.Close()
		return nil, nil, err
	}
	return root, guard, nil
}

// Exported forms of the S3 binding checks for the provisioning path, so a
// provisioned identity always fits a binding the adapter accepts.
func S3EndpointValid(endpoint string) bool                  { return s3EndpointValid(endpoint) }
func S3BucketValid(bucket string) bool                      { return s3BucketValid(bucket) }
func S3PrefixValid(prefix string) bool                      { return s3PrefixValid(prefix) }
func S3ObjectLockContractValid(c S3ObjectLockContract) bool { return s3ObjectLockContractValid(c) }
