package server

import (
	"errors"
	"ur-backupos/internal/auditnet"
	native "ur-backupos/internal/restic"
	"ur-backupos/internal/restorebinding"
	"ur-backupos/internal/restreceiver"
)

// LocalRestores only references existing private profiles. It cannot provision
// targets or grant authority from browser/request fields.
type LocalRestores struct {
	Destinations []LocalRestoreDestination `json:"destinations"`
	Automatic    bool                      `json:"automatic"`
	LiteralV2    bool                      `json:"literal_v2"`
	Catalogs     bool                      `json:"catalogs,omitempty"`
}
type LocalRestoreDestination struct {
	Registry      string `json:"registry"`
	DestinationID string `json:"destination_id"`
	PolicyID      string `json:"policy_id"`
}

// appendPresent adds only the paths a binding actually carries: a restore-only
// binding has no source profile, and an empty entry would reject every
// registry open.
func appendPresent(paths []string, values ...string) []string {
	for _, value := range values {
		if value != "" {
			paths = append(paths, value)
		}
	}
	return paths
}

func configureLocalRestores(cfg Config, c LocalJobs, witness *auditnet.Client, receiver *restreceiver.Receiver, out *native.Config) error {
	if c.Restores == nil {
		return nil
	}
	reject := errors.New("private server restore profiles unavailable")
	if c.SourceProcess == nil || len(c.Restores.Destinations) < 1 || len(c.Restores.Destinations) > 32 {
		return reject
	}
	protected := []string{cfg.CertificateFile, cfg.KeyFile, cfg.ClientCAFile, out.Store.Directory(), c.Binary, c.RuntimeDirectory, c.VaultIdentity, c.SourceProcess.Binary, c.SourceProcess.ScratchDirectory}
	if cfg.AuditWitnessFile != "" {
		protected = append(protected, cfg.AuditWitnessFile)
	}
	if witness != nil {
		protected = append(protected, witness.TrustFiles()...)
	}
	if receiver != nil {
		p := receiver.Configuration()
		protected = append(protected, p.DataDirectory, p.RuntimeDirectory)
	}
	for _, b := range c.Bindings {
		if b.RestoreOnly {
			// The client source path is not an appliance path; protecting a
			// foreign path would fail every registry open on this host.
			protected = appendPresent(protected, b.RepositoryPath, b.SourceProfileDirectory)
			continue
		}
		protected = appendPresent(protected, b.SourcePath, b.RepositoryPath, b.SourceProfileDirectory)
	}
	for _, d := range c.Restores.Destinations {
		protected = append(protected, d.Registry)
	}
	seen := map[string]bool{}
	bindings := make([]restorebinding.Binding, 0, len(c.Restores.Destinations))
	for _, d := range c.Restores.Destinations {
		key := d.DestinationID + ":" + d.PolicyID
		if seen[key] {
			return reject
		}
		seen[key] = true
		registry, err := restorebinding.Open(d.Registry, protected)
		if errors.Is(err, restorebinding.ErrRoot) {
			return errors.Join(reject, err)
		}
		if err != nil {
			return reject
		}
		b, err := registry.Lookup(d.DestinationID, d.PolicyID)
		if err != nil {
			return reject
		}
		matches := false
		for _, source := range c.Bindings {
			if source.PolicyID == b.PolicyID() && source.SourceID == b.SourceID() && source.RepositoryID == b.RepositoryID() {
				matches = true
				break
			}
		}
		if !matches {
			return reject
		}
		for _, source := range c.Bindings {
			if source.PolicyID == b.PolicyID() && source.SourceID == b.SourceID() && source.RepositoryID == b.RepositoryID() && source.RestoreOnly && c.Restores.Catalogs {
				// A catalog job would be a non-restore claim of an agent-executed
				// policy: refuse the profile instead of publishing it.
				return reject
			}
		}
		bindings = append(bindings, b)
	}
	if c.Restores.Catalogs {
		covered := map[string]bool{}
		for _, b := range bindings {
			covered[b.PolicyID()] = true
		}
		for _, source := range c.Bindings {
			if !covered[source.PolicyID] {
				return reject
			}
		}
	}
	// Publish together, so a rejected later profile leaves no partial capability.
	out.RestoreTargets = true
	out.RestoreJobs = c.Restores.Automatic
	out.RestoreLiteralV2 = c.Restores.LiteralV2
	out.CatalogJobs = c.Restores.Catalogs
	out.RestoreDestinations = bindings
	return nil
}
