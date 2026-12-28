package server

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/auditnet"
	"ur-backupos/internal/objectrepo"
	"ur-backupos/internal/restgateway"
	native "ur-backupos/internal/restic"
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

// openAgentRepositories publishes every S3 repository of the completion owner
// to its bound agent through the gateway. The same immutable binding then
// receives a computer's backup and verifies it; there is no second list that
// could drift. RustFS and its keys stay on this side.
func openAgentRepositories(cfg Config, store *state.Store, receiver *restreceiver.Receiver) (objects []*objectrepo.Repository, gateway *restgateway.Gateway, err error) {
	if cfg.AgentCompletion == nil {
		return nil, nil, nil
	}
	defer func() {
		if err != nil {
			closeAgentRepositories(objects, nil)
			objects = nil
		}
	}()
	var backends []restgateway.Backend
	for _, b := range cfg.AgentCompletion.Bindings {
		if b.RepositoryKind != "s3" {
			continue
		}
		if receiver != nil {
			return objects, nil, errors.New("agent repositories and native receiver are exclusive")
		}
		repository, openErr := native.OpenAgentRepository(context.Background(), store, cfg.AgentCompletion.VaultIdentity, b)
		if openErr != nil {
			return objects, nil, errors.New("agent repository unavailable")
		}
		objects = append(objects, repository)
		backends = append(backends, restgateway.Backend{Binding: restgateway.Binding{SourceID: b.SourceID, RepositoryID: b.RepositoryID}, Handler: repository.Handler(objectrepo.Append)})
	}
	if len(backends) == 0 {
		return nil, nil, nil
	}
	gateway, err = restgateway.NewBackends(backends)
	return objects, gateway, err
}

// serveRepository runs one object transfer. A revocation ends the transfer that
// is running, not only the next one.
func serveRepository(w http.ResponseWriter, r *http.Request, store *state.Store, repositories *restgateway.Gateway, principal access.Principal, fp string, bootstrap bool) {
	ctx, unwatch := store.UntilRevoked(r.Context(), principal.ID)
	defer unwatch()
	// Asked again now that a revocation can no longer be missed.
	if !bootstrap {
		if _, err := store.AuthenticateIdentity(ctx, fp, time.Now()); err != nil {
			http.Error(w, "client authentication required", http.StatusUnauthorized)
			return
		}
	}
	repositories.ServeAgent(w, r.WithContext(ctx), principal)
}

func closeAgentRepositories(objects []*objectrepo.Repository, gateway *restgateway.Gateway) {
	if gateway != nil {
		gateway.Close()
	}
	for _, repository := range objects {
		repository.Close()
	}
}
