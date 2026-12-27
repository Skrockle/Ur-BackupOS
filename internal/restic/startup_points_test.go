package restic

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"ur-backupos/internal/state"
)

// Two plans in a lab with six finished restores needed 30 engine calls and 47
// seconds at every start. The number of readings must follow the plans, not
// the history, and each restore must still be checked against its own point.
func TestStartupReadsEachRepositoryOnce(t *testing.T) {
	instance := strings.Repeat("a", 32)
	a := &Adapter{manifest: runtimeManifest{Instance: instance}}
	reads := map[string]int{}
	fail := true
	inventories := map[string]startupInventory{}
	startup := &startupPoints{seen: map[string]startupInventory{}, read: func(_ context.Context, _ state.Claim, b Binding) (startupInventory, error) {
		if fail {
			return startupInventory{}, ErrEngine
		}
		reads[b.PolicyID]++
		return inventories[b.PolicyID], nil
	}}
	ctx := context.Background()
	type restore struct {
		claim, point state.Claim
		request      state.RestoreRequest
	}
	bindings := map[string]Binding{}
	restores := map[string][]restore{}
	for _, policy := range []string{"daily", "weekly"} {
		b := Binding{PolicyID: policy, SourceID: "source-" + policy, SourcePath: "/data", RestoreOnly: true}
		bindings[policy] = b
		found := startupInventory{raw: map[string]string{}}
		for i := range 50 {
			execution := fmt.Sprintf("%032x", i+1)
			id := fmt.Sprintf("%064x", i+1)
			job := state.Claim{Job: state.Job{ID: fmt.Sprintf("job-%d", i), PolicyID: policy, Kind: "backup", State: "succeeded"}, ExecutionID: execution, Reference: id}
			found.points = append(found.points, Snapshot{ID: id, Hostname: b.SourceID, Paths: []string{"/data"}, Tags: executionTags(instance, policy, job.ID, execution)})
			found.raw[id] = policy + id
			restores[policy] = append(restores[policy], restore{state.Claim{Job: state.Job{ID: "restore", PolicyID: policy, Kind: "restore"}}, job, state.RestoreRequest{PointReference: id}})
		}
		inventories[policy] = found
	}
	first := restores["daily"][0]
	if _, err := a.restorePointDigest(ctx, first.claim, bindings["daily"], first.point, first.request, startup); err == nil {
		t.Fatal("failed reading accepted")
	}
	fail = false
	for policy, list := range restores {
		for _, r := range list {
			digest, err := a.restorePointDigest(ctx, r.claim, bindings[policy], r.point, r.request, startup)
			if err != nil || digest != policy+r.request.PointReference {
				t.Fatal("restore not checked against its own point", policy, digest, err)
			}
			raw, err := a.evidenceDigests(ctx, r.claim, bindings[policy], startup)
			if err != nil || raw[r.request.PointReference] != digest {
				t.Fatal("other digest", err)
			}
		}
	}
	if reads["daily"] != 1 || reads["weekly"] != 1 {
		t.Fatal("repository read again for each restore", reads)
	}
	// The shared reading does not loosen the attribution of a point.
	b := bindings["daily"]
	other := restores["daily"][1]
	for name, change := range map[string]func(*state.Claim, *state.RestoreRequest){
		"missing point": func(_ *state.Claim, r *state.RestoreRequest) { r.PointReference = strings.Repeat("f", 64) },
		"other point":   func(_ *state.Claim, r *state.RestoreRequest) { r.PointReference = other.request.PointReference },
		"other run":     func(j *state.Claim, _ *state.RestoreRequest) { j.ExecutionID = other.point.ExecutionID },
		"other job":     func(j *state.Claim, _ *state.RestoreRequest) { j.ID = other.point.ID },
		"unfinished":    func(j *state.Claim, _ *state.RestoreRequest) { j.State = "running" },
	} {
		job, request := first.point, first.request
		change(&job, &request)
		if _, err := a.restorePointDigest(ctx, first.claim, b, job, request, startup); err == nil {
			t.Error(name, "accepted")
		}
	}
	// A live claim and a repository of this owner never use it.
	claimed := first.claim
	claimed.Token = "token"
	if _, err := startup.inventory(ctx, claimed, b); err == nil {
		t.Error("startup reading used under a claim")
	}
	b.RestoreOnly = false
	if _, err := startup.inventory(ctx, first.claim, b); err == nil {
		t.Error("startup reading used for an owned repository")
	}
}
