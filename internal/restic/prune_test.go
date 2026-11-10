package restic

import (
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/archives"
)

// The prune argument filter collects only deletion candidates: kept points
// never become forget arguments, and only valid native snapshot digests pass.
func TestPruneArgsCollectOnlyDeletableDigests(t *testing.T) {
	now := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	verdicts := []archives.Verdict{
		{ID: strings.Repeat("a", 64), Kept: true, Reason: "pinned"},
		{ID: strings.Repeat("b", 64), Kept: false, DeleteAt: now.Add(time.Hour)},
		{ID: "0not-a-native-digest", Kept: false, DeleteAt: now.Add(time.Hour)},
		{ID: strings.Repeat("c", 64), Kept: true, Reason: "newest", DeleteAt: now.Add(time.Hour)},
	}
	args := pruneArgs(verdicts)
	if len(args) != 1 || args[0] != strings.Repeat("b", 64) {
		t.Fatalf("prune args must collect only deletable digests: %v", args)
	}
	if len(pruneArgs(nil)) != 0 {
		t.Fatal("empty verdicts must produce no forget arguments")
	}
	if len(pruneArgs([]archives.Verdict{{ID: strings.Repeat("a", 64), Kept: true, Reason: "pinned"}})) != 0 {
		t.Fatal("kept points must never become forget arguments")
	}
}
