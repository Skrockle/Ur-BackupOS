package server

import "testing"

func TestConsoleAnswersToItsNames(t *testing.T) {
	old := systemName
	systemName = func() (string, bool) { return "keller-nas", true }
	t.Cleanup(func() { systemName = old })
	for host, want := range map[string]bool{"keller-nas:9301": true, "Keller-NAS.local:9301": true, "keller-nas:9300": false, "keller-nas": false, "keller-nas.evil.example:9301": false, "keller-nas.local.evil.example:9301": false, "nas.local:9301": false, ".local:9301": false, "keller-nas.local.:9301": false} {
		if ownName(host, 9301) != want {
			t.Error(host)
		}
	}
	systemName = func() (string, bool) { return "", false }
	if ownName(":9301", 9301) || ownName(".local:9301", 9301) {
		t.Error("answers without a name")
	}
}
