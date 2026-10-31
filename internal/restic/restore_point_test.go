package restic

import (
	"strings"
	"testing"
	"ur-backupos/internal/state"
)

func TestRestorePointRequiresCommittedReceiptAndExactPointJob(t *testing.T) {
	instance := strings.Repeat("a", 32)
	b := Binding{PolicyID: "daily", SourceID: "source", SourcePath: "/private/source"}
	job := state.Claim{Job: state.Job{ID: "point-job", PolicyID: "daily", Kind: "backup", State: "succeeded"}, ExecutionID: strings.Repeat("b", 32), Attempt: 1, Reference: strings.Repeat("c", 64)}
	req := makeRequest(instance, b, job)
	result := resultRecord{Format: 1, RequestDigest: objectDigest(req), Status: "committed", Exit: 0, Started: true, SnapshotID: job.Reference, SnapshotDigest: strings.Repeat("d", 64)}
	point := Snapshot{ID: job.Reference, Hostname: b.SourceID, Paths: []string{b.SourcePath}, Tags: executionTags(instance, b.PolicyID, job.ID, job.ExecutionID)}
	op := operation{Request: req, Result: &result}
	if !matchesRestorePoint(&op, instance, b, job, point) {
		t.Fatal("complete point rejected")
	}
	for _, status := range []string{"failed", "deferred", "absent"} {
		bad := result
		bad.Status = status
		bad.Exit = 3
		if matchesRestorePoint(&operation{Request: req, Result: &bad}, instance, b, job, point) {
			t.Fatal("rejected artifact became restore point", status)
		}
	}
	for _, change := range []func(*state.Claim){func(j *state.Claim) { j.State = "running" }, func(j *state.Claim) { j.Kind = "restore" }, func(j *state.Claim) { j.Attempt++ }, func(j *state.Claim) { j.ID = "other" }, func(j *state.Claim) { j.Reference = strings.Repeat("e", 64) }} {
		bad := job
		change(&bad)
		if matchesRestorePoint(&op, instance, b, bad, point) {
			t.Fatal("foreign or uncommitted job accepted")
		}
	}
	point.Paths = []string{"/other"}
	if matchesRestorePoint(&op, instance, b, job, point) {
		t.Fatal("changed source accepted")
	}
}
