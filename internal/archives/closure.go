// Package archives computes the dependencies needed for an independent archive.
package archives

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	ErrInvalidCatalog = errors.New("archive catalogue has ambiguous point identities")
	ErrEmptySelection = errors.New("no archive points selected")
	ErrMissingPoint   = errors.New("required archive point is missing")
	ErrUncommitted    = errors.New("required archive point is not committed")
	ErrCycle          = errors.New("archive dependency cycle")
)

type Point struct {
	ID        string   `json:"id"`
	Committed bool     `json:"committed"`
	DependsOn []string `json:"depends_on"`
}

// Closure returns all required committed point IDs, dependencies before children.
// A successful model result does not prove that their native data has been copied.
func Closure(points []Point, requested []string) ([]string, error) {
	if len(requested) == 0 {
		return nil, ErrEmptySelection
	}
	catalog := make(map[string]Point, len(points))
	for _, point := range points {
		if _, exists := catalog[point.ID]; exists || strings.TrimSpace(point.ID) == "" {
			return nil, fmt.Errorf("%w: %q", ErrInvalidCatalog, point.ID)
		}
		catalog[point.ID] = point
	}
	state := make(map[string]uint8, len(points))
	var result []string
	var visit func(string) error
	visit = func(id string) error {
		point, exists := catalog[id]
		if !exists {
			return fmt.Errorf("%w: %q", ErrMissingPoint, id)
		}
		if !point.Committed {
			return fmt.Errorf("%w: %q", ErrUncommitted, id)
		}
		switch state[id] {
		case 1:
			return fmt.Errorf("%w: %q", ErrCycle, id)
		case 2:
			return nil
		}
		state[id] = 1
		parents := append([]string(nil), point.DependsOn...)
		sort.Strings(parents)
		for _, parent := range parents {
			if err := visit(parent); err != nil {
				return err
			}
		}
		state[id] = 2
		result = append(result, id)
		return nil
	}
	selected := append([]string(nil), requested...)
	sort.Strings(selected)
	for _, id := range selected {
		if err := visit(id); err != nil {
			return nil, err
		}
	}
	return result, nil
}
