package state

import (
	"context"
	"strings"
	"testing"
)

// Untrusted selection patterns (SEC-011) fail closed without a side effect:
// options injection, traversal, absolute patterns, control characters,
// over-limit counts and duplicates across both lists are rejected; only the
// qualified live-file mode is expressible (REQ-CLIENT-002).
func TestValidSourceSelectionRejectsUntrustedPatterns(t *testing.T) {
	valid := SourceSelection{PolicyID: "s3-daily", Mode: "live-files", Exclude: []string{"cache/**", "*.tmp"}}
	if !ValidSourceSelection(valid) {
		t.Fatal("valid selection rejected")
	}
	if !ValidSourceSelection(SourceSelection{PolicyID: "s3-daily", Mode: "live-files"}) {
		t.Fatal("selection without patterns rejected")
	}
	otherMode := valid
	otherMode.Mode = "rest-server"
	if ValidSourceSelection(otherMode) {
		t.Fatal("unqualified mode accepted")
	}
	emptyMode := valid
	emptyMode.Mode = ""
	if ValidSourceSelection(emptyMode) {
		t.Fatal("empty mode accepted")
	}
	injection := valid
	injection.Exclude = []string{"-password-file"}
	if ValidSourceSelection(injection) {
		t.Fatal("options injection accepted")
	}
	traversal := valid
	traversal.Exclude = []string{"a/../secrets"}
	if ValidSourceSelection(traversal) {
		t.Fatal("traversal accepted")
	}
	absolute := valid
	absolute.Include = []string{"/etc/passwd"}
	if ValidSourceSelection(absolute) {
		t.Fatal("absolute pattern accepted")
	}
	duplicate := SourceSelection{PolicyID: "s3-daily", Mode: "live-files", Include: []string{"keep/**"}, Exclude: []string{"keep/**"}}
	if ValidSourceSelection(duplicate) {
		t.Fatal("duplicate pattern across lists accepted")
	}
	overLimit := SourceSelection{PolicyID: "s3-daily", Mode: "live-files", Exclude: make([]string, maxSelectionPatterns+1)}
	for i := range overLimit.Exclude {
		overLimit.Exclude[i] = strings.Repeat("a", 8) + string(rune('a'+i%26)) + string(rune('a'+(i/26)%26)) + string(rune('a'+(i/676)%26)) + string(rune('a'+(i/17576)%26))
	}
	if ValidSourceSelection(overLimit) {
		t.Fatal("over-limit count accepted")
	}
	control := valid
	control.Exclude = []string{"bad\x00pattern"}
	if ValidSourceSelection(control) {
		t.Fatal("control character accepted")
	}
	badID := valid
	badID.PolicyID = "has space"
	if ValidSourceSelection(badID) {
		t.Fatal("unsafe policy id accepted")
	}
}

// The selection rides on a new policy creation through the audited owner; an
// invalid selection is rejected without a side effect, a valid one is stored.
func TestCreateConfigurationStoresSourceSelection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	ctx := context.Background()
	caller := LocalVaultCaller()
	if err := s.CreateSource(ctx, Source{ID: "src", Kind: "linux"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTarget(ctx, Target{ID: "tgt", Kind: "s3"}); err != nil {
		t.Fatal(err)
	}
	change := Configuration{
		Policy:    &Policy{ID: "plan", SourceID: "src", TargetID: "tgt"},
		Selection: &SourceSelection{PolicyID: "plan", Mode: "live-files", Exclude: []string{"cache/**"}},
	}
	if err := s.CreateConfiguration(ctx, caller, change); err != nil {
		t.Fatal("valid selection rejected", err)
	}
	var mode string
	if err := s.db.QueryRow("SELECT mode FROM policy_selection WHERE policy_id='plan'").Scan(&mode); err != nil || mode != "live-files" {
		t.Fatal("selection not stored", err)
	}
	bad := Configuration{
		Policy:    &Policy{ID: "plan2", SourceID: "src", TargetID: "tgt"},
		Selection: &SourceSelection{PolicyID: "plan2", Mode: "rest-server"},
	}
	if err := s.CreateConfiguration(ctx, caller, bad); err == nil {
		t.Fatal("invalid selection accepted")
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM policy_selection WHERE policy_id='plan2'").Scan(&count); err != nil || count != 0 {
		t.Fatal("invalid selection left a row")
	}
}

func TestCreateConfigurationStoresScheduleAndSelection(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	ctx := context.Background()
	if err := s.CreateSource(ctx, Source{ID: "src", Kind: "linux"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTarget(ctx, Target{ID: "tgt", Kind: "s3"}); err != nil {
		t.Fatal(err)
	}
	change := Configuration{
		Policy:    &Policy{ID: "plan", SourceID: "src", TargetID: "tgt"},
		Schedule:  &Schedule{ID: "plan", PolicyID: "plan", Zone: "UTC", Hour: 4},
		Selection: &SourceSelection{PolicyID: "plan", Mode: "live-files", Exclude: []string{"cache/**"}},
	}
	if err := s.CreateConfiguration(ctx, LocalVaultCaller(), change); err != nil {
		t.Fatal(err)
	}
	got, err := s.SourceSelectionForPolicy(ctx, "plan")
	if err != nil || got.Mode != "live-files" || len(got.Exclude) != 1 || got.Exclude[0] != "cache/**" {
		t.Fatalf("selection missing or changed: %+v, err=%v", got, err)
	}
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM schedules WHERE id='plan'").Scan(&count); err != nil || count != 1 {
		t.Fatalf("schedule missing: count=%d err=%v", count, err)
	}
}

func TestCreateConfigurationSelectionFailureRollsBackSchedule(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	ctx := context.Background()
	if err := s.CreateSource(ctx, Source{ID: "src", Kind: "linux"}); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateTarget(ctx, Target{ID: "tgt", Kind: "s3"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("CREATE TRIGGER reject_selection BEFORE INSERT ON policy_selection BEGIN SELECT RAISE(ABORT, 'synthetic failure'); END"); err != nil {
		t.Fatal(err)
	}
	change := Configuration{
		Policy:    &Policy{ID: "plan", SourceID: "src", TargetID: "tgt"},
		Schedule:  &Schedule{ID: "plan", PolicyID: "plan", Zone: "UTC", Hour: 4},
		Selection: &SourceSelection{PolicyID: "plan", Mode: "live-files"},
	}
	if err := s.CreateConfiguration(ctx, LocalVaultCaller(), change); err == nil {
		t.Fatal("selection insert failure accepted")
	}
	for _, query := range []string{"SELECT count(*) FROM policies WHERE id='plan'", "SELECT count(*) FROM schedules WHERE id='plan'", "SELECT count(*) FROM policy_selection WHERE policy_id='plan'"} {
		var count int
		if err := s.db.QueryRow(query).Scan(&count); err != nil || count != 0 {
			t.Fatalf("partial configuration: query=%s count=%d err=%v", query, count, err)
		}
	}
}
