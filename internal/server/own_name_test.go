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

func TestMovedToFollowsTheNameTheBrowserUsed(t *testing.T) {
	old := systemName
	systemName = func() (string, bool) { return "keller-nas", true }
	t.Cleanup(func() { systemName = old })
	for host, want := range map[string]string{
		"keller-nas.local:9301": "https://dach.local:9301/admin/system/host",
		"Keller-NAS:9301":       "https://dach:9301/admin/system/host",
		"192.168.1.20:9301":     "",
		"backup.example:443":    "",
		"keller-nas.local":      "",
	} {
		if got := movedTo(host, "dach"); got != want {
			t.Errorf("%s: %q, want %q", host, got, want)
		}
	}
	if got := movedTo("keller-nas.local:9301", "keller-nas"); got != "" {
		t.Error("same name", got)
	}
}
