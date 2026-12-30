package server

import (
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func recoveryPool(recovery string) string {
	return `,"pool":{"engine":"RustFS","version":"1.0.7","ready":true,"read_quorum":true,"write_quorum":true,"missing_drives":0,"unavailable_drives":0,"sets":[{"slots":[1,2]}],"recovery":` + recovery + `}`
}

func TestStorageShowsReplacementRecovery(t *testing.T) {
	path := newStorageObservationFixturePath(t)
	now := time.Now().UTC().Truncate(time.Second)
	write := func(recovery string) {
		if err := os.WriteFile(path, []byte(targetObservation(now, recoveryPool(recovery))), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	f := browserFixtureWithConfig(t, false, false, func(c *Config) { c.StorageObservationFile = path })
	admin := catalogBrowserLogin(t, f, "admin")
	page := func() string {
		code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/storage", nil)
		if code != 200 {
			t.Fatal("status", code)
		}
		return body
	}
	write(`{"definitive":true,"records":[{"state":"completed","targets":1}],"blocked":[],"unidentified_drives":0}`)
	if body := page(); !strings.Contains(body, "Disk replacement") || !strings.Contains(body, "No open replacement") || !strings.Contains(body, "Completed") {
		t.Fatal("quiet recovery not shown")
	}
	write(fmt.Sprintf(`{"definitive":false,"records":[{"state":"waiting_for_replacement","targets":2,"reason":"slot s3 offline"}],"blocked":[{"reason":"<b>generation unverifiable</b>","since":%q,"reserves_targets":true}],"unidentified_drives":1}`, now.Format(time.RFC3339)))
	body := page()
	for _, want := range []string{"Needs attention", "Waiting for replacement", "slot s3 offline", "&lt;b&gt;generation unverifiable&lt;/b&gt;", "Blocked recoveries"} {
		if !strings.Contains(body, want) {
			t.Fatalf("attention view lacks %q", want)
		}
	}
	if strings.Contains(body, "<b>generation") {
		t.Fatal("engine reason not escaped")
	}
}

func TestStorageRecoveryRejectsBadBlocks(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for name, recovery := range map[string]string{
		"state":     `{"definitive":true,"records":[{"state":"done","targets":1}],"blocked":[]}`,
		"targets":   `{"definitive":true,"records":[{"state":"running","targets":-1}],"blocked":[]}`,
		"control":   `{"definitive":true,"records":[{"state":"running","targets":1,"reason":"a\nb"}],"blocked":[]}`,
		"long":      `{"definitive":true,"records":[{"state":"running","targets":1,"reason":"` + strings.Repeat("x", 161) + `"}],"blocked":[]}`,
		"future":    fmt.Sprintf(`{"definitive":true,"records":[],"blocked":[{"reason":"x","since":%q,"reserves_targets":false}]}`, now.Add(time.Hour).Format(time.RFC3339)),
		"no reason": fmt.Sprintf(`{"definitive":true,"records":[],"blocked":[{"reason":"","since":%q,"reserves_targets":false}]}`, now.Format(time.RFC3339)),
		"drives":    `{"definitive":true,"records":[],"blocked":[],"unidentified_drives":1025}`,
	} {
		path := newStorageObservationFixturePath(t)
		os.WriteFile(path, []byte(targetObservation(now, recoveryPool(recovery))), 0o600)
		if _, err := readStorageObservation(path); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
}
