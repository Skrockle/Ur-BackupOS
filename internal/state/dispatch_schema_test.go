package state

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestDispatchSchemaStagingRejectsUnboundOrIncompleteRows(t *testing.T) {
	s, _ := testStore(t)
	defer s.Close()
	seed(t, s)
	ctx := context.Background()
	now := time.Now().UTC()
	cert := testCredential(t, 90, now)
	if _, e := s.InviteIdentity(ctx, agentPrincipal(), cert, now); e != nil {
		t.Fatal(e)
	}
	tx, e := s.db.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()

	insert := `INSERT INTO agent_dispatches(execution_id,job_id,policy_id,identity_id,owner_epoch) VALUES(?,?,?,?,?)`
	if _, e = tx.ExecContext(ctx, insert, strings.Repeat("a", 32), "job-1", "daily", "agent-1", s.epoch); e != nil {
		t.Fatal(e)
	}
	for _, identity := range []string{"unknown", ""} {
		if _, e = tx.ExecContext(ctx, insert, strings.Repeat("b", 32), "job-1", "daily", identity, s.epoch); e == nil {
			t.Fatal("unbound dispatch accepted")
		}
	}
	if _, e = tx.ExecContext(ctx, "UPDATE agent_dispatches SET last_sequence=1"); e == nil {
		t.Fatal("sequence without observation accepted")
	}
	if _, e = tx.ExecContext(ctx, "UPDATE agent_dispatches SET observation_json=?", strings.Repeat("x", 4097)); e == nil {
		t.Fatal("oversized observation accepted")
	}
}

func makeSchemaEight(t *testing.T, s *Store) {
	t.Helper()
	dropRestoreForLegacy(t, s.db)
	for _, q := range []string{"DROP TABLE execution_admissions", "DROP TABLE agent_dispatches", "PRAGMA user_version=8"} {
		if _, e := s.db.Exec(q); e != nil {
			t.Fatal(e)
		}
	}
}
