// Package sourceprofile validates locally provisioned backup selections. A
// valid profile alone never grants execution or application consistency.
package sourceprofile

import (
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/identifiers"
)

var ErrProfile = errors.New("local source profile rejected")

type Profile struct {
	Format       int           `json:"format"`
	PolicyID     string        `json:"policy_id"`
	SourceID     string        `json:"source_id"`
	RepositoryID string        `json:"repository_id"`
	Root         string        `json:"root"`
	Consistency  string        `json:"consistency"`
	ExplicitLive bool          `json:"explicit_live"`
	Paths        []string      `json:"paths"`
	ExcludePaths []string      `json:"exclude_paths"`
	App          *AppSelection `json:"app,omitempty"`
}

// AppSelection is the explicitly chosen application scope: the engine, the
// bound container socket and the bounded inventory roots. A valid profile
// never grants execution or application consistency by itself.
type AppSelection struct {
	Engine string   `json:"engine"`
	Socket string   `json:"socket"`
	Roots  []string `json:"roots"`
}

// appConsistencyForms are the consistency values a profile may carry. The
// coordinated form exists in the decision document but is only claimable
// once the coordinated transaction is proven; until then every application
// finding stays explicitly live.
var appConsistencyForms = map[string]bool{"docker-app-live-files": true}

// validSocket accepts only an absolute, clean unix socket path within the
// bounded length; the unbounded host socket stays a documented rejection.
func validSocket(value string) bool {
	return len(value) > 1 && len(value) <= 4096 && filepath.IsAbs(value) && filepath.Clean(value) == value && !strings.ContainsAny(value, "\r\n\x00")
}

func literalRelative(value string, root bool) bool {
	if len(value) < 1 || len(value) > 4096 || !fs.ValidPath(value) || (!root && value == ".") || strings.ContainsAny(value, "\\*?[]\r\n\x00") {
		return false
	}
	for _, r := range value {
		if r < 32 || r == 127 {
			return false
		}
	}
	return true
}
func (p Profile) Validate(binding agentwire.Binding) error {
	if p.Format != 1 || !binding.Valid() || p.SourceID != binding.SourceID || p.RepositoryID != binding.RepositoryID || !identifiers.Valid(p.PolicyID) || !filepath.IsAbs(p.Root) || filepath.Clean(p.Root) != p.Root || p.Root == string(filepath.Separator) || len(p.Root) > 4096 || strings.ContainsAny(p.Root, "\r\n\x00") || !p.ExplicitLive || len(p.Paths) < 1 || len(p.Paths) > 32 || len(p.ExcludePaths) > 64 {
		return ErrProfile
	}
	if p.App == nil {
		if p.Consistency != "live-files" {
			return ErrProfile
		}
	} else {
		// The application scope is only valid with the live application
		// finding form; the coordinated form stays claimable until the
		// coordinated transaction is proven.
		if !appConsistencyForms[p.Consistency] || p.App.Engine != "docker" {
			return ErrProfile
		}
		if !validSocket(p.App.Socket) {
			return ErrProfile
		}
		if len(p.App.Roots) < 1 || len(p.App.Roots) > 16 {
			return ErrProfile
		}
		for _, name := range p.App.Roots {
			if !filepath.IsAbs(name) || filepath.Clean(name) != name || name == string(filepath.Separator) || len(name) > 4096 || strings.ContainsAny(name, "\r\n\x00") {
				return ErrProfile
			}
		}
	}
	allowed := false
	for _, id := range binding.PolicyIDs {
		if id == p.PolicyID {
			allowed = true
		}
	}
	if !allowed {
		return ErrProfile
	}
	for i, selection := range [][]string{p.Paths, p.ExcludePaths} {
		seen := map[string]bool{}
		for _, name := range selection {
			if !literalRelative(name, i == 0) || seen[name] {
				return ErrProfile
			}
			seen[name] = true
		}
	}
	return nil
}
