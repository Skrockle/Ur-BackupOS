package restic

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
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
}

// restRepository reports whether the binding addresses the repository through
// the pinned REST server rather than the local repository path.
func restRepository(b Binding) bool { return b.RepositoryKind == "rest" }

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
	SourceProcess                           *SourceProcessConfig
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
		if !identifiers.Valid(b.PolicyID) || !identifiers.Valid(b.SourceID) || !identifiers.Valid(b.RepositoryID) || !digestID(b.NativeRepositoryID) || !digestID(b.NativeConfigSHA256) || !identifiers.Valid(b.Password.ID) || b.Password.Version < 1 || b.Password.Version > 32 || seen[b.PolicyID] || seen["repo:"+b.RepositoryID] || seen["source:"+b.SourceID] {
			return runtimeManifest{}, ErrUnavailable
		}
		if c.SourceProcess == nil {
			if b.SourceProfileDirectory != "" || b.SourceProfileSHA256 != "" {
				return runtimeManifest{}, ErrUnavailable
			}
		} else if !digestID(b.SourceProfileSHA256) || b.SourceProfileDirectory == "" {
			return runtimeManifest{}, ErrUnavailable
		}
		seen[b.PolicyID] = true
		seen["repo:"+b.RepositoryID] = true
		seen["source:"+b.SourceID] = true
		deferredSource := !create && c.SourceProcess != nil
		if restRepository(b) && (b.RepositoryURL == "" || b.CACertPath == "" || !filepath.IsAbs(b.CACertPath) || filepath.Clean(b.CACertPath) != b.CACertPath) {
			return runtimeManifest{}, ErrIdentity
		}
		if !filepath.IsAbs(b.SourcePath) || filepath.Clean(b.SourcePath) != b.SourcePath || b.SourcePath == string(filepath.Separator) {
			return runtimeManifest{}, ErrUnavailable
		}
		if !deferredSource && privateDirectory(b.SourcePath) != nil || !restRepository(b) && privateDirectory(b.RepositoryPath) != nil || verifyConfig(b) != nil {
			return runtimeManifest{}, ErrUnavailable
		}
		if contained(b.SourcePath, c.VaultIdentity) || contained(b.SourcePath, c.Store.Directory()) || contained(c.Store.Directory(), b.SourcePath) {
			return runtimeManifest{}, ErrIdentity
		}
		if !restRepository(b) && (contained(b.RepositoryPath, c.VaultIdentity) || contained(b.RepositoryPath, c.Store.Directory()) || contained(c.Store.Directory(), b.RepositoryPath)) {
			return runtimeManifest{}, ErrIdentity
		}
		paths := []string{b.SourcePath}
		if !restRepository(b) {
			paths = append(paths, b.RepositoryPath)
		}
		for _, p := range paths {
			if contained(p, c.RuntimeDirectory) || contained(c.RuntimeDirectory, p) {
				return runtimeManifest{}, ErrUnavailable
			}
		}
		if c.SourceProcess != nil {
			for _, path := range paths {
				if contained(path, c.SourceProcess.ScratchDirectory) || contained(c.SourceProcess.ScratchDirectory, path) {
					return runtimeManifest{}, ErrUnavailable
				}
			}
		}
		if !restRepository(b) && (contained(b.SourcePath, b.RepositoryPath) || contained(b.RepositoryPath, b.SourcePath)) {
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
	}
	for i, a := range out.Bindings {
		for _, b := range out.Bindings[i+1:] {
			for _, ap := range []string{a.SourcePath, a.RepositoryPath} {
				for _, bp := range []string{b.SourcePath, b.RepositoryPath} {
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
