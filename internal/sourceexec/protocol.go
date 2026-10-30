// Package sourceexec owns the unprivileged, local live-file launcher protocol.
// It supplies no independent source/dispatch/secret or backend-commit authority.
package sourceexec

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/sourceprofile"
	"ur-backupos/internal/strictjson"
)

const MaxPlanBytes = 64 << 10
const MaxHeartbeatBytes = 512
const HeartbeatWindow = 5 * time.Second

var ErrPlan = errors.New("source launcher request rejected")

type Plan struct {
	Instance      string                `json:"instance,omitempty"`
	Format        int                   `json:"format"`
	Profile       sourceprofile.Profile `json:"profile"`
	Binding       agentwire.Binding     `json:"binding"`
	Offer         agentwire.Offer       `json:"offer"`
	MaximumMillis int64                 `json:"maximum_millis"`
	StartBefore   time.Time             `json:"start_before,omitempty"`
}
type Heartbeat struct {
	Format      int       `json:"format"`
	ExecutionID string    `json:"execution_id"`
	Sequence    uint64    `json:"sequence"`
	LeaseUntil  time.Time `json:"lease_until"`
}

func DecodePlan(data []byte, now time.Time) (Plan, error) {
	var p Plan
	if len(data) == 0 || len(data) > MaxPlanBytes || strictjson.Decode(data, &p) != nil || p.Format != 1 || p.MaximumMillis < 1 || p.MaximumMillis > int64(7*24*time.Hour/time.Millisecond) || p.Profile.Validate(p.Binding) != nil || p.Offer.PolicyID != p.Profile.PolicyID || !p.StartBefore.Equal(p.Offer.StartBefore) || (!p.StartBefore.IsZero() && (p.StartBefore.Year() < 2000 || p.StartBefore.Year() >= 2200 || !now.Before(p.StartBefore))) {
		return Plan{}, ErrPlan
	}
	if p.Instance != "" {
		if _, e := backuptags.New(p.Instance, p.Offer.PolicyID, p.Offer.JobID, p.Offer.ExecutionID); e != nil {
			return Plan{}, ErrPlan
		}
	}
	wire, e := json.Marshal([]agentwire.Offer{p.Offer})
	if e != nil {
		return Plan{}, ErrPlan
	}
	if _, e = agentwire.DecodeOffers(wire, p.Binding, now); e != nil {
		return Plan{}, ErrPlan
	}
	return p, nil
}
func decodeHeartbeat(data []byte, plan Plan, sequence uint64, lease, now time.Time) (Heartbeat, error) {
	var h Heartbeat
	if sequence >= 604800 || len(data) == 0 || len(data) > MaxHeartbeatBytes || strictjson.Decode(data, &h) != nil || h.Format != 1 || h.ExecutionID != plan.Offer.ExecutionID || h.Sequence == 0 || h.Sequence != sequence+1 || h.Sequence > 604800 || h.LeaseUntil.Before(lease) || !now.Before(h.LeaseUntil) || h.LeaseUntil.After(now.Add(10*time.Minute)) {
		return Heartbeat{}, ErrPlan
	}
	return h, nil
}
func literalPattern(path string) string {
	return strings.NewReplacer("\\", "\\\\", "*", "\\*", "?", "\\?", "[", "\\[", "]", "\\]").Replace(filepath.ToSlash(path))
}
func arguments(p Plan) []string {
	args := []string{"restic", "--repo", "/proc/self/fd/7", "--password-file", "/proc/self/fd/5", "--json", "--no-cache", "backup", "--host", p.Profile.SourceID}
	if p.Instance == "" {
		args = append(args, "--tag", "urbackupos-source-v1", "--tag", "urbackupos-execution:"+p.Offer.ExecutionID)
	} else {
		tags, _ := backuptags.New(p.Instance, p.Offer.PolicyID, p.Offer.JobID, p.Offer.ExecutionID)
		for _, tag := range tags {
			args = append(args, "--tag", tag)
		}
	}
	for _, name := range p.Profile.ExcludePaths {
		args = append(args, "--exclude", literalPattern(filepath.Join(p.Profile.Root, filepath.FromSlash(name))))
	}
	args = append(args, "--")
	for _, name := range p.Profile.Paths {
		args = append(args, filepath.Join(p.Profile.Root, filepath.FromSlash(name)))
	}
	return args
}

// startCutoff retains a monotonic local deadline after accepting the wall-clock
// deadline. A backwards clock correction cannot grant more local start time.
func startCutoff(p Plan, observed time.Time) time.Time {
	if p.StartBefore.IsZero() {
		return time.Time{}
	}
	return observed.Add(p.StartBefore.Sub(observed))
}
func startPermitted(p Plan, cutoff, now time.Time) bool {
	return p.StartBefore.IsZero() || (!cutoff.IsZero() && now.Before(p.StartBefore) && now.Before(cutoff))
}
