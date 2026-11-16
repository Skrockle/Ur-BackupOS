package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"ur-backupos/internal/strictjson"
)

// SourceSelection is the qualified per-policy file selection: bounded
// include/exclude pattern lists and the consistency profile the execution
// must apply. The mode is fail-closed (only the qualified live-file mode is
// expressible, REQ-CLIENT-002); the record is configuration, never an
// execution permission.
type SourceSelection struct {
	PolicyID string   `json:"policy_id"`
	Mode     string   `json:"mode"`
	Include  []string `json:"include"`
	Exclude  []string `json:"exclude"`
}

// Qualified selection limits (SEC-011): bounded count and size per list;
// patterns are relative, free of options injection, traversal and control
// characters.
const (
	maxSelectionPatterns   = 32
	maxSelectionPatternLen = 256
)

// ValidSourceSelection enforces the qualified selection contract. Untrusted
// patterns are rejected without a side effect: options injection (leading
// dash), traversal (dot-dot segments), absolute patterns, control characters
// and duplicates across both lists fail closed.
func ValidSourceSelection(v SourceSelection) bool {
	if !validID(v.PolicyID) || v.Mode != "live-files" {
		return false
	}
	if len(v.Include) > maxSelectionPatterns || len(v.Exclude) > maxSelectionPatterns {
		return false
	}
	seen := map[string]bool{}
	for _, list := range [][]string{v.Include, v.Exclude} {
		for _, pattern := range list {
			if !validSelectionPattern(pattern) || seen[pattern] {
				return false
			}
			seen[pattern] = true
		}
	}
	return true
}

func validSelectionPattern(pattern string) bool {
	if len(pattern) < 1 || len(pattern) > maxSelectionPatternLen {
		return false
	}
	if strings.HasPrefix(pattern, "-") || strings.HasPrefix(pattern, "/") {
		return false
	}
	for _, r := range pattern {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	for _, segment := range strings.Split(pattern, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}

// SourceSelectionForPolicy reads the qualified per-policy file selection; an
// absent selection is the zero value, never an implied default. A stored
// model that no longer satisfies the qualified contract fails closed.
func (s *Store) SourceSelectionForPolicy(ctx context.Context, policyID string) (SourceSelection, error) {
	var mode, include, exclude string
	err := s.db.QueryRowContext(ctx,
		"SELECT mode,include,exclude FROM policy_selection WHERE policy_id=?", policyID).
		Scan(&mode, &include, &exclude)
	if err == sql.ErrNoRows {
		return SourceSelection{PolicyID: policyID}, nil
	}
	if err != nil {
		return SourceSelection{}, err
	}
	selection := SourceSelection{PolicyID: policyID, Mode: mode}
	if strictjson.Decode([]byte(include), &selection.Include) != nil || strictjson.Decode([]byte(exclude), &selection.Exclude) != nil {
		return SourceSelection{}, errors.New("stored source selection unparsable")
	}
	if !ValidSourceSelection(selection) {
		return SourceSelection{}, errors.New("stored source selection rejected")
	}
	return selection, nil
}

// insertSelectionTx stores the validated selection as configuration; the
// pattern lists stay bounded JSON arrays.
func insertSelectionTx(ctx context.Context, tx *sql.Tx, v SourceSelection) error {
	include, err := json.Marshal(v.Include)
	if err != nil {
		return err
	}
	exclude, err := json.Marshal(v.Exclude)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx,
		"INSERT INTO policy_selection(policy_id,mode,include,exclude,created) VALUES(?,?,?,?,?)",
		v.PolicyID, v.Mode, string(include), string(exclude), time.Now().UTC().Unix())
	return err
}
