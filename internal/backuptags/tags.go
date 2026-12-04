// Package backuptags shares typed snapshot attribution, never launch authority.
package backuptags

import (
	"encoding/hex"
	"errors"
	"strings"
	"ur-backupos/internal/identifiers"
)

var ErrTags = errors.New("snapshot attribution rejected")

func ValidRandom(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 16 && hex.EncodeToString(b) == s
}
func New(instance, policy, job, execution string) ([]string, error) {
	if !ValidRandom(instance) || !ValidRandom(execution) || !identifiers.Valid(policy) || !identifiers.Valid(job) {
		return nil, ErrTags
	}
	return []string{"ubos-instance:" + instance, "ubos-policy:" + policy, "ubos-job:" + job, "ubos-execution:" + execution}, nil
}
func Parse(tags []string) (instance, policy, job, execution string, err error) {
	if len(tags) != 4 {
		return "", "", "", "", ErrTags
	}
	seen := map[string]bool{}
	for _, tag := range tags {
		key, value, ok := strings.Cut(tag, ":")
		if !ok || seen[key] {
			return "", "", "", "", ErrTags
		}
		seen[key] = true
		switch key {
		case "ubos-instance":
			instance = value
		case "ubos-policy":
			policy = value
		case "ubos-job":
			job = value
		case "ubos-execution":
			execution = value
		default:
			return "", "", "", "", ErrTags
		}
	}
	if _, e := New(instance, policy, job, execution); e != nil {
		return "", "", "", "", e
	}
	return
}

// ManifestRole marks the separate native snapshot that carries the source
// launcher's structural manifest for one execution. It is never a data point:
// the attribution of a manifest snapshot is the four execution tags plus
// exactly this role tag.
const ManifestRole = "ubos-role:manifest"

// NewManifest returns the attribution of one execution's manifest snapshot.
func NewManifest(instance, policy, job, execution string) ([]string, error) {
	tags, err := New(instance, policy, job, execution)
	if err != nil {
		return nil, err
	}
	return append(tags, ManifestRole), nil
}

// ParseManifest parses the attribution of a manifest snapshot: exactly the
// four execution tags plus the manifest role tag, each once. A data point
// (four tags) is not a manifest snapshot and the reverse.
func ParseManifest(tags []string) (instance, policy, job, execution string, err error) {
	if len(tags) != 5 {
		return "", "", "", "", ErrTags
	}
	rest := make([]string, 0, 4)
	roles := 0
	for _, tag := range tags {
		if tag == ManifestRole {
			roles++
			continue
		}
		rest = append(rest, tag)
	}
	if roles != 1 {
		return "", "", "", "", ErrTags
	}
	return Parse(rest)
}
