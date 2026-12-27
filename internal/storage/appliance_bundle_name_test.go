package storage

import "testing"

func TestApplianceNamesOfRealPackages(t *testing.T) {
	for _, name := range []string{"NetworkManager", "NetworkManager-libnm", "libstdc++", "libcom_err", "shim-x64"} {
		if !validApplianceName(name) {
			t.Errorf("%q refused", name)
		}
	}
	for _, name := range []string{"", "-a", ".a", "a/b", "a b", "a\n", "Ä", "../a"} {
		if validApplianceName(name) {
			t.Errorf("%q accepted", name)
		}
	}
}
