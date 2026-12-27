// Package sourceexec owns the unprivileged, local live-file launcher protocol.
// It supplies no independent source/dispatch/secret or backend-commit authority.
package sourceexec

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"time"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/processwatch"
	"ur-backupos/internal/repochannel"
	"ur-backupos/internal/sourcemanifest"
	"ur-backupos/internal/sourceprofile"
	"ur-backupos/internal/strictjson"
)

const MaxPlanBytes = 64 << 10
const MaxHeartbeatBytes = processwatch.MaxHeartbeatBytes
const HeartbeatWindow = processwatch.HeartbeatWindow

var ErrPlan = errors.New("source launcher request rejected")

type Plan struct {
	Instance      string                `json:"instance,omitempty"`
	Format        int                   `json:"format"`
	Profile       sourceprofile.Profile `json:"profile"`
	Binding       agentwire.Binding     `json:"binding"`
	Offer         agentwire.Offer       `json:"offer"`
	MaximumMillis int64                 `json:"maximum_millis"`
	StartBefore   time.Time             `json:"start_before,omitempty"`
	// NativeRepositoryID binds a manifest run to the protected local native
	// repository identity. It attributes the manifest only; the launcher never
	// learns or checks it against the repository.
	NativeRepositoryID string `json:"native_repository_id,omitempty"`
	// ChannelConfigSHA256 marks a network repository: the repository role holds
	// only a private channel, whose configuration object must have this digest.
	ChannelConfigSHA256 string `json:"channel_config_sha256,omitempty"`
}

// repositoryAddress names the repository role; it never carries an endpoint.
func repositoryAddress(p Plan) string {
	if p.ChannelConfigSHA256 != "" {
		return repochannel.Address("/proc/self/fd/7")
	}
	return "/proc/self/fd/7"
}

type Heartbeat = processwatch.Heartbeat

func DecodePlan(data []byte, now time.Time) (Plan, error) {
	var p Plan
	if len(data) == 0 || len(data) > MaxPlanBytes || strictjson.Decode(data, &p) != nil || p.Format != 1 || p.MaximumMillis < 1 || p.MaximumMillis > int64(7*24*time.Hour/time.Millisecond) || p.Profile.Validate(p.Binding) != nil || p.Offer.PolicyID != p.Profile.PolicyID || !p.StartBefore.Equal(p.Offer.StartBefore) || (!p.StartBefore.IsZero() && (p.StartBefore.Year() < 2000 || p.StartBefore.Year() >= 2200 || !now.Before(p.StartBefore))) {
		return Plan{}, ErrPlan
	}
	if p.NativeRepositoryID != "" && !nativeRepositoryID(p.NativeRepositoryID) {
		return Plan{}, ErrPlan
	}
	if p.ChannelConfigSHA256 != "" && !restoreDigest(p.ChannelConfigSHA256) {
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
func nativeRepositoryID(value string) bool {
	raw, e := hex.DecodeString(value)
	return e == nil && len(raw) == 32 && hex.EncodeToString(raw) == value
}

// ManifestName is the fixed private runtime file of one execution's manifest.
// The execution ID is validated hex, so the name never contains a separator.
func ManifestName(p Plan) string { return "source-manifest-" + p.Offer.ExecutionID }

// manifestReady reports whether a decoded plan can attribute a manifest
// snapshot: an instance and the native repository identity are mandatory.
func manifestReady(p Plan) bool {
	_, e := backuptags.NewManifest(p.Instance, p.Offer.PolicyID, p.Offer.JobID, p.Offer.ExecutionID)
	return e == nil && nativeRepositoryID(p.NativeRepositoryID)
}

// manifestBinding derives the manifest header exclusively from the plan.
func manifestBinding(p Plan) sourcemanifest.Binding {
	return sourcemanifest.Binding{Format: sourcemanifest.Format, Instance: p.Instance, JobID: p.Offer.JobID, ExecutionID: p.Offer.ExecutionID, PolicyID: p.Offer.PolicyID, SourceID: p.Profile.SourceID, RepositoryID: p.Profile.RepositoryID, NativeRepositoryID: p.NativeRepositoryID}
}

// manifestArguments backs up only the private manifest file, relative to the
// runtime working directory, with the execution tags plus the manifest role.
func manifestArguments(p Plan) []string {
	args := []string{"restic", "--repo", repositoryAddress(p), "--password-file", "/proc/self/fd/5", "--json", "--no-cache", "backup", "--host", p.Profile.SourceID}
	tags, _ := backuptags.NewManifest(p.Instance, p.Offer.PolicyID, p.Offer.JobID, p.Offer.ExecutionID)
	for _, tag := range tags {
		args = append(args, "--tag", tag)
	}
	return append(args, "--", ManifestName(p))
}

func decodeHeartbeat(data []byte, plan Plan, sequence uint64, lease, now time.Time) (Heartbeat, error) {
	h, err := processwatch.DecodeHeartbeat(data, plan.Offer.ExecutionID, sequence, lease, now)
	if err != nil {
		return Heartbeat{}, ErrPlan
	}
	return h, nil
}

func literalPattern(path string) string {
	return literalpaths.LiteralPattern(filepath.ToSlash(path))
}
func arguments(p Plan) []string {
	args := []string{"restic", "--repo", repositoryAddress(p), "--password-file", "/proc/self/fd/5", "--json", "--no-cache", "backup", "--host", p.Profile.SourceID}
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
