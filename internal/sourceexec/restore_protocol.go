package sourceexec

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
	"ur-backupos/internal/agentwire"
	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/literalpaths"
	"ur-backupos/internal/repochannel"
	"ur-backupos/internal/strictjson"
)

// RestorePlan is private launcher metadata, never an agent offer/start grant.
// The controller owns claim, point, profile, target, secret and journal authority.
type RestorePlan struct {
	Format             int             `json:"format"`
	Instance           string          `json:"instance"`
	Offer              agentwire.Offer `json:"offer"`
	DestinationID      string          `json:"destination_id"`
	DestinationDigest  string          `json:"destination_digest"`
	TargetIdentity     string          `json:"target_identity"`
	IntentDigest       string          `json:"intent_digest"`
	NativeConfigSHA256 string          `json:"native_config_sha256"`
	SnapshotID         string          `json:"snapshot_id"`
	SnapshotDigest     string          `json:"snapshot_digest"`
	SourceRoot         string          `json:"source_root"`
	Paths              []string        `json:"paths"`
	MaximumMillis      int64           `json:"maximum_millis"`
	// Channel marks a network repository: the repository role then holds only
	// the private read channel and an empty lock directory, no repository data.
	Channel bool `json:"channel,omitempty"`
	// ServiceOwner marks files of another computer: they are written as the
	// service user, and the engine gets EPERM for every change of the owner.
	ServiceOwner bool `json:"service_owner,omitempty"`
}

func restoreDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == 32 && hex.EncodeToString(decoded) == value
}
func DecodeRestorePlan(data []byte, now time.Time) (RestorePlan, error) {
	var p RestorePlan
	if len(data) == 0 || len(data) > MaxPlanBytes || strictjson.Decode(data, &p) != nil || (p.Format != 1 && p.Format != 2) || p.MaximumMillis < 1 || p.MaximumMillis > int64(7*24*time.Hour/time.Millisecond) || now.Year() < 2000 || now.Year() >= 2200 {
		return RestorePlan{}, ErrPlan
	}
	o := p.Offer
	if _, err := backuptags.New(p.Instance, o.PolicyID, o.JobID, o.ExecutionID); err != nil {
		return RestorePlan{}, ErrPlan
	}
	if o.ProtocolVersion != agentwire.OfferVersion || o.Operation != "restore" || !identifiers.Valid(o.SourceID) || !identifiers.Valid(o.RepositoryID) || !now.Before(o.LeaseUntil) || o.LeaseUntil.After(now.Add(10*time.Minute)) || !identifiers.Valid(p.DestinationID) {
		return RestorePlan{}, ErrPlan
	}
	if !o.StartBefore.IsZero() && (o.StartBefore.Year() < 2000 || o.StartBefore.Year() >= 2200 || !now.Before(o.StartBefore)) {
		return RestorePlan{}, ErrPlan
	}
	var fields struct {
		Offer map[string]json.RawMessage `json:"offer"`
	}
	if json.Unmarshal(data, &fields) != nil {
		return RestorePlan{}, ErrPlan
	}
	raw, present := fields.Offer["start_before"]
	if !present || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return RestorePlan{}, ErrPlan
	}
	for _, value := range []string{p.DestinationDigest, p.TargetIdentity, p.IntentDigest, p.NativeConfigSHA256, p.SnapshotID, p.SnapshotDigest} {
		if !restoreDigest(value) {
			return RestorePlan{}, ErrPlan
		}
	}
	if len(p.SourceRoot) > 4096 || !utf8.ValidString(p.SourceRoot) || !filepath.IsAbs(p.SourceRoot) || filepath.Clean(p.SourceRoot) != p.SourceRoot || strings.Contains(p.SourceRoot, "\\") {
		return RestorePlan{}, ErrPlan
	}
	for _, r := range p.SourceRoot {
		if r < 32 || r == 127 {
			return RestorePlan{}, ErrPlan
		}
	}
	canonical, err := literalpaths.CanonicalPaths(p.Paths)
	if err != nil || !slices.Equal(p.Paths, canonical) || p.Format == 1 && (len(p.Paths) != 1 || p.Paths[0] != ".") {
		return RestorePlan{}, ErrPlan
	}
	return p, nil
}
func restoreArguments(p RestorePlan) []string {
	repository := "/repository"
	if p.Channel {
		repository = repochannel.Address("/repository")
	}
	args := []string{"restic", "--repo", repository, "--password-file", "/proc/self/fd/5", "--json", "--no-cache", "restore", p.SnapshotID + ":" + p.SourceRoot, "--target", "/target", "--verify", "--overwrite", "never"}
	if p.Format == 2 && !(len(p.Paths) == 1 && p.Paths[0] == ".") {
		for _, name := range p.Paths {
			args = append(args, "--include", "/"+literalpaths.LiteralPattern(name))
		}
	}
	return args
}
