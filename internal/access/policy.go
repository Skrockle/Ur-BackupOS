// Package access is the shared server-side authorization contract. Principals
// come from verified controller bindings, never from request role/scope fields.
package access

import (
	"errors"
	"slices"
	"ur-backupos/internal/identifiers"
)

type Role string

const (
	Administrator     Role = "administrator"
	BackupOperator    Role = "backupoperator"
	Auditor           Role = "auditor"
	DevelopmentStatus Role = "status"
	Scraper           Role = "metrics"
	Agent             Role = "agent"
)

type Action string

const (
	// NativeRepository is agent-only access to the bounded append-only transport.
	NativeRepository    Action = "repository.native"
	ReadStatus          Action = "status.read"
	ReadMetrics         Action = "metrics.read"
	ReadObject          Action = "object.read"
	ReadSource          Action = "source.read"
	ReadRepository      Action = "repository.read"
	StartBackup         Action = "backup.start"
	StartArchive        Action = "archive.start"
	RestoreNew          Action = "restore.new"
	RestoreOverwrite    Action = "restore.overwrite"
	Prune               Action = "repository.prune"
	ManageIdentities    Action = "identities.manage"
	ManageStorage       Action = "storage.manage"
	ManageConfiguration Action = "configuration.manage"
)

type Principal struct {
	ID            string
	Role          Role
	SourceIDs     []string
	RepositoryIDs []string
}
type Scope struct {
	SourceID      string
	RepositoryIDs []string
}

func validIDs(ids []string, maximum int) bool {
	if len(ids) > maximum {
		return false
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !identifiers.Valid(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func (p Principal) Validate() error {
	if !identifiers.Valid(p.ID) || !validIDs(p.SourceIDs, 64) || !validIDs(p.RepositoryIDs, 64) {
		return errors.New("invalid identity binding")
	}
	switch p.Role {
	case Administrator, DevelopmentStatus, Scraper:
		if len(p.SourceIDs) != 0 || len(p.RepositoryIDs) != 0 {
			return errors.New("unexpected identity scopes")
		}
	case BackupOperator, Auditor:
		if len(p.SourceIDs) == 0 || len(p.RepositoryIDs) == 0 {
			return errors.New("identity requires explicit object scopes")
		}
	case Agent:
		if len(p.SourceIDs) != 1 || len(p.RepositoryIDs) != 1 {
			return errors.New("agent requires one source and repository")
		}
	default:
		return errors.New("unknown identity role")
	}
	return nil
}

// Allows requires EVERY participating resource, including the second archive
// repository. A role grant never bypasses the independent job/retention gates.
func (p Principal) Allows(action Action, scope Scope) bool {
	if p.Validate() != nil {
		return false
	}
	global := scope.SourceID == "" && len(scope.RepositoryIDs) == 0
	switch action {
	case NativeRepository:
		return p.Role == Agent && scope.SourceID == p.SourceIDs[0] && len(scope.RepositoryIDs) == 1 && scope.RepositoryIDs[0] == p.RepositoryIDs[0]
	case ReadStatus:
		return global && (p.Role == Administrator || p.Role == BackupOperator || p.Role == Auditor || p.Role == DevelopmentStatus)
	case ReadMetrics:
		return global && p.Role == Scraper
	case ReadSource:
		return validIDScopeSource(scope) && (p.Role == Administrator || ((p.Role == BackupOperator || p.Role == Auditor) && slices.Contains(p.SourceIDs, scope.SourceID)))
	case ReadRepository:
		return scope.SourceID == "" && len(scope.RepositoryIDs) == 1 && validIDs(scope.RepositoryIDs, 1) && (p.Role == Administrator || ((p.Role == BackupOperator || p.Role == Auditor) && slices.Contains(p.RepositoryIDs, scope.RepositoryIDs[0])))
	case ManageIdentities, ManageStorage, ManageConfiguration:
		return global && p.Role == Administrator
	case ReadObject, StartBackup, StartArchive, RestoreNew, RestoreOverwrite, Prune:
	default:
		return false
	}
	if !identifiers.Valid(scope.SourceID) || len(scope.RepositoryIDs) == 0 || !validIDs(scope.RepositoryIDs, 2) {
		return false
	}
	if action == StartArchive && len(scope.RepositoryIDs) != 2 {
		return false
	}
	if p.Role == Administrator {
		return true
	}
	if p.Role != BackupOperator && p.Role != Auditor && p.Role != Agent {
		return false
	}
	if action != ReadObject && (p.Role == Auditor || p.Role == Agent || (action != StartBackup && action != StartArchive && action != RestoreNew)) {
		return false
	}
	if !slices.Contains(p.SourceIDs, scope.SourceID) {
		return false
	}
	for _, id := range scope.RepositoryIDs {
		if !slices.Contains(p.RepositoryIDs, id) {
			return false
		}
	}
	return true
}

func validIDScopeSource(scope Scope) bool {
	return identifiers.Valid(scope.SourceID) && len(scope.RepositoryIDs) == 0
}
