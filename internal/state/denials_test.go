package state

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func denials(t *testing.T, s *Store) (out []VaultEvent) {
	t.Helper()
	events, err := s.VaultAuditAll(context.Background(), LocalVaultCaller())
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		if e.Action == "identity.denied" {
			out = append(out, e)
		}
	}
	return out
}

// knownIdentities adds identities that own a certificate.
func knownIdentities(t *testing.T, s *Store, n int) (fingerprints []string) {
	t.Helper()
	now := time.Now()
	for i := range n {
		fp := fmt.Sprintf("%064x", i+0xabc000)
		fingerprints = append(fingerprints, fp)
		if _, err := s.db.Exec("INSERT INTO identities(id,role,state) VALUES(?,'agent','active')", fmt.Sprintf("pc-%d", i)); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec("INSERT INTO identity_credentials(fingerprint,identity_id,not_before,not_after) VALUES(?,?,?,?)", fp, fmt.Sprintf("pc-%d", i), now.Unix(), now.Add(time.Hour).Unix()); err != nil {
			t.Fatal(err)
		}
	}
	return fingerprints
}

func TestLoudRequesterHidesNobody(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	fps := knownIdentities(t, s, 2)
	deny := func(fp, reason string, at time.Time) {
		t.Helper()
		if err := s.NoteIdentityDenial(ctx, Denied{Fingerprint: fp, Reason: reason}, at); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 50 {
		deny(fps[0], DeniedAccess, now.Add(time.Duration(i)*time.Second))
	}
	deny(fps[0], DeniedRequest, now.Add(time.Minute))
	deny(fps[1], DeniedAccess, now.Add(time.Minute))
	got := map[string]int{}
	for _, e := range denials(t, s) {
		got[e.Actor+" "+e.Subject]++
	}
	if len(got) != 3 || got["pc-0 access"] != deniedEntries || got["pc-0 request"] != 1 || got["pc-1 access"] != 1 {
		t.Fatal(got)
	}
}

func TestHeldDenialsSurviveARestart(t *testing.T) {
	s, dir, _ := vaultFixture(t)
	ctx, now := context.Background(), time.Now().UTC().Truncate(time.Second)
	for i := range 41 {
		if err := s.NoteIdentityDenial(ctx, Denied{Reason: DeniedRequest}, now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.NoteIdentityDenial(ctx, Denied{Reason: DeniedRequest}, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	all := denials(t, s)
	if len(all) != deniedEntries+1 {
		t.Fatal(len(all))
	}
	summaries := 0
	for _, e := range all {
		if n, first, last, ok := HeldDenials(e); ok {
			summaries++
			if n != 41-deniedEntries || !first.Equal(now.Add(deniedEntries*time.Second)) || !last.Equal(now.Add(40*time.Second)) {
				t.Fatal(n, first, last)
			}
		}
	}
	if summaries != 1 {
		t.Fatal("summaries", summaries)
	}
}

func TestManyRequestersShareEntries(t *testing.T) {
	s, _, _ := vaultFixture(t)
	defer s.Close()
	ctx, now := context.Background(), time.Now().UTC()
	fps := knownIdentities(t, s, 60)
	for i := range 20 {
		for _, fp := range fps {
			if err := s.NoteIdentityDenial(ctx, Denied{Fingerprint: fp, Reason: DeniedAccess}, now.Add(time.Duration(i)*time.Second)); err != nil {
				t.Fatal(err)
			}
		}
		// Unknown certificates and names never become an actor of their own.
		if err := s.NoteIdentityDenial(ctx, Denied{Fingerprint: fmt.Sprintf("%064x", i+1), ID: "made-up", Reason: "made-up"}, now); err != nil {
			t.Fatal(err)
		}
	}
	actors := map[string]int{}
	for _, e := range denials(t, s) {
		actors[e.Actor]++
	}
	if len(actors) != deniedRequesters+2 || actors[otherRequesters] != deniedEntries || actors[unknownRequester] != deniedEntries {
		t.Fatal(actors)
	}
	var counted int
	if err := s.db.QueryRow("SELECT count FROM identity_denials").Scan(&counted); err != nil || counted != 20*61 {
		t.Fatal(counted, err)
	}
}
