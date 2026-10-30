package server

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/restgateway"
	"ur-backupos/internal/restreceiver"
	"ur-backupos/internal/state"
)

func pathContains(parent, child string) bool {
	rel, e := filepath.Rel(parent, child)
	return e == nil && (rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}
func newRepositoryGateway(cfg Config, store *state.Store, witness *auditnet.Client, receiver *restreceiver.Receiver, bindings []restgateway.Binding) (*restgateway.Gateway, error) {
	reject := errors.New("native repository binding unavailable")
	if len(bindings) < 1 || len(bindings) > 32 {
		return nil, reject
	}
	profile := receiver.Configuration()
	protected := []string{store.Directory(), cfg.KeyFile, cfg.CertificateFile, cfg.ClientCAFile}
	if cfg.AuditWitnessFile != "" {
		protected = append(protected, cfg.AuditWitnessFile)
	}
	if witness != nil {
		protected = append(protected, witness.TrustFiles()...)
	}
	for _, input := range protected {
		canonical, e := filepath.EvalSymlinks(input)
		if e != nil {
			return nil, reject
		}
		for _, directory := range []string{profile.DataDirectory, profile.RuntimeDirectory} {
			if pathContains(directory, canonical) || pathContains(canonical, directory) {
				return nil, reject
			}
		}
	}
	snapshot, e := store.Snapshot(context.Background())
	if e != nil {
		return nil, reject
	}
	pairs := map[string]bool{}
	local := map[string]bool{}
	for _, target := range snapshot.Targets {
		local[target.ID] = target.Kind == "local"
	}
	for _, policy := range snapshot.Policies {
		pairs[policy.SourceID+"/"+policy.TargetID] = true
	}
	sources, repositories := map[string]bool{}, map[string]bool{}
	for _, binding := range bindings {
		if sources[binding.SourceID] || repositories[binding.RepositoryID] || !local[binding.RepositoryID] || !pairs[binding.SourceID+"/"+binding.RepositoryID] {
			return nil, reject
		}
		sources[binding.SourceID] = true
		repositories[binding.RepositoryID] = true
	}
	return restgateway.New(receiver.Socket(), bindings)
}
