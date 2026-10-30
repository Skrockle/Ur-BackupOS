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
	Format       int      `json:"format"`
	PolicyID     string   `json:"policy_id"`
	SourceID     string   `json:"source_id"`
	RepositoryID string   `json:"repository_id"`
	Root         string   `json:"root"`
	Consistency  string   `json:"consistency"`
	ExplicitLive bool     `json:"explicit_live"`
	Paths        []string `json:"paths"`
	ExcludePaths []string `json:"exclude_paths"`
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
	if p.Format != 1 || !binding.Valid() || p.SourceID != binding.SourceID || p.RepositoryID != binding.RepositoryID || !identifiers.Valid(p.PolicyID) || !filepath.IsAbs(p.Root) || filepath.Clean(p.Root) != p.Root || p.Root == string(filepath.Separator) || len(p.Root) > 4096 || strings.ContainsAny(p.Root, "\r\n\x00") || p.Consistency != "live-files" || !p.ExplicitLive || len(p.Paths) < 1 || len(p.Paths) > 32 || len(p.ExcludePaths) > 64 {
		return ErrProfile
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
