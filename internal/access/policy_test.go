package access

import "testing"

func TestRoleAndObjectMatrix(t *testing.T) {
	own := Scope{SourceID: "source", RepositoryIDs: []string{"local", "usb"}}
	for _, role := range []Role{Administrator, BackupOperator, Auditor, DevelopmentStatus, Scraper} {
		p := Principal{ID: "identity", Role: role}
		if role == BackupOperator || role == Auditor {
			p.SourceIDs = []string{"source"}
			p.RepositoryIDs = []string{"local", "usb"}
		}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		for _, action := range []Action{ReadObject, StartBackup, StartArchive, RestoreNew, RestoreOverwrite, Prune, ManageIdentities, ManageStorage, ReadStatus, ReadMetrics, "unknown"} {
			scope := own
			if action == ManageIdentities || action == ManageStorage || action == ReadStatus || action == ReadMetrics {
				scope = Scope{}
			}
			want := false
			switch action {
			case ReadStatus:
				want = role != Scraper
			case ReadMetrics:
				want = role == Scraper
			case ManageIdentities, ManageStorage, Prune, RestoreOverwrite:
				want = role == Administrator
			case ReadObject:
				want = role == Administrator || role == BackupOperator || role == Auditor
			case StartBackup, StartArchive, RestoreNew:
				want = role == Administrator || role == BackupOperator
			}
			if got := p.Allows(action, scope); got != want {
				t.Errorf("%s / %s: %v want %v", role, action, got, want)
			}
		}
	}
}

func TestAllResourcesAndMalformedBindingsFailClosed(t *testing.T) {
	p := Principal{ID: "operator", Role: BackupOperator, SourceIDs: []string{"source"}, RepositoryIDs: []string{"local"}}
	if p.Allows(StartArchive, Scope{SourceID: "source", RepositoryIDs: []string{"local"}}) {
		t.Fatal("archive authorized without destination repository")
	}
	for _, scope := range []Scope{{}, {SourceID: "other", RepositoryIDs: []string{"local"}}, {SourceID: "source", RepositoryIDs: []string{"other"}}, {SourceID: "source", RepositoryIDs: []string{"local", "usb"}}, {SourceID: "source", RepositoryIDs: []string{"local", "local"}}, {SourceID: "../source", RepositoryIDs: []string{"local"}}} {
		if p.Allows(ReadObject, scope) {
			t.Fatalf("invalid or incomplete scope allowed: %+v", scope)
		}
	}
	for _, bad := range []Principal{{ID: "unknown", Role: "root"}, {ID: "incomplete", Role: BackupOperator}, {ID: "escape/id", Role: Administrator}, {ID: "duplicate", Role: Auditor, SourceIDs: []string{"source", "source"}, RepositoryIDs: []string{"local"}}, {ID: "ambiguous", Role: Administrator, SourceIDs: []string{"source"}}} {
		if bad.Validate() == nil || bad.Allows(ReadStatus, Scope{}) {
			t.Fatal("malformed principal authorized")
		}
	}
}

func TestAgentHasOnlyAssignedObjectReads(t *testing.T) {
	p := Principal{ID: "agent", Role: Agent, SourceIDs: []string{"source"}, RepositoryIDs: []string{"repo"}}
	own := Scope{SourceID: "source", RepositoryIDs: []string{"repo"}}
	if p.Validate() != nil || !p.Allows(ReadObject, own) {
		t.Fatal("agent cannot read own object")
	}
	for _, action := range []Action{ReadStatus, ReadMetrics, ManageIdentities, ManageStorage, StartBackup, StartArchive, RestoreNew, RestoreOverwrite, Prune} {
		if p.Allows(action, Scope{}) || p.Allows(action, own) {
			t.Fatal("agent received unrelated authority", action)
		}
	}
	p.SourceIDs = append(p.SourceIDs, "other")
	if p.Validate() == nil {
		t.Fatal("multi-source agent allowed")
	}
}

func TestConfigurationAndInventoryScopes(t *testing.T) {
	for _, role := range []Role{Administrator, BackupOperator, Auditor, Agent, DevelopmentStatus, Scraper} {
		p := Principal{ID: "test", Role: role}
		if role == BackupOperator || role == Auditor || role == Agent {
			p.SourceIDs = []string{"own"}
			p.RepositoryIDs = []string{"own"}
		}
		if p.Allows(ManageConfiguration, Scope{}) != (role == Administrator) {
			t.Fatal("configuration role", role)
		}
		read := role == Administrator || role == BackupOperator || role == Auditor
		if p.Allows(ReadSource, Scope{SourceID: "own"}) != read || p.Allows(ReadRepository, Scope{RepositoryIDs: []string{"own"}}) != read {
			t.Fatal("inventory role", role)
		}
		if role != Administrator && (p.Allows(ReadSource, Scope{SourceID: "other"}) || p.Allows(ReadRepository, Scope{RepositoryIDs: []string{"other"}})) {
			t.Fatal("foreign inventory", role)
		}
		if p.Allows(ReadSource, Scope{SourceID: "own", RepositoryIDs: []string{"own"}}) || p.Allows(ReadRepository, Scope{}) || p.Allows(ManageConfiguration, Scope{SourceID: "own"}) {
			t.Fatal("ambiguous scope", role)
		}
	}
}

func TestNativeTransportIsAgentOnlyAndExactlyScoped(t *testing.T) {
	own := Scope{SourceID: "source", RepositoryIDs: []string{"repo"}}
	for _, role := range []Role{Agent, Administrator, BackupOperator, Auditor, Scraper, DevelopmentStatus} {
		p := Principal{ID: "identity", Role: role}
		if role == Agent || role == BackupOperator || role == Auditor {
			p.SourceIDs = []string{"source"}
			p.RepositoryIDs = []string{"repo"}
		}
		if p.Allows(NativeRepository, own) != (role == Agent) {
			t.Fatal("native transport privilege", role)
		}
		for _, scope := range []Scope{{}, {SourceID: "foreign", RepositoryIDs: []string{"repo"}}, {SourceID: "source", RepositoryIDs: []string{"foreign"}}, {SourceID: "source", RepositoryIDs: []string{"repo", "repo"}}} {
			if p.Allows(NativeRepository, scope) {
				t.Fatal("native scope widened")
			}
		}
	}
}
