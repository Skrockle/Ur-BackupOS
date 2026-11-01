package jobs

import (
	"strings"
	"testing"
	"ur-backupos/internal/state"
)

func restoreProbe(policy string) *routedProbe {
	p := probe(policy)
	p.scope.Kinds = []string{"backup", "restore"}
	p.scope.Restores = []state.RestoreClaimCapability{{PolicyID: policy, DestinationID: "destination-" + policy, DestinationDigest: strings.Repeat("a", 64), Selection: state.RestoreWholeRoot}}
	return p
}
func TestRouterPreservesPerPolicyRestoreCapabilitiesAndCopies(t *testing.T) {
	a, b := restoreProbe("a"), restoreProbe("b")
	router, err := NewRouter(a, b)
	if err != nil {
		t.Fatal(err)
	}
	scope := router.ClaimScope()
	if len(scope.Restores) != 2 {
		t.Fatal("router dropped restricted restore authority", scope)
	}
	a.scope.Restores[0].DestinationDigest = ""
	scope.Restores[0].DestinationDigest = ""
	retained := router.ClaimScope()
	if retained.Validate() != nil || len(retained.Restores) != 2 {
		t.Fatal("caller altered retained restore capabilities")
	}
	for _, capability := range retained.Restores {
		if capability.DestinationDigest != strings.Repeat("a", 64) {
			t.Fatal("caller widened or erased private scope")
		}
	}
}
func TestRouterRejectsMixedRestrictedAndLegacyRestoreScopes(t *testing.T) {
	a, b := restoreProbe("a"), restoreProbe("b")
	b.scope.Restores = nil
	if _, err := NewRouter(a, b); err == nil {
		t.Fatal("restricted child acquired legacy unrestricted scope")
	}
}
