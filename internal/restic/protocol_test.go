package restic

import (
	"strings"
	"testing"
)

func summaryJSON() string {
	return `{"message_type":"summary","snapshot_id":"` + strings.Repeat("a", 64) + `","backup_start":"2026-10-29T02:00:00Z","backup_end":"2026-10-29T02:00:01Z","total_duration":1}`
}
func TestSummaryAcceptsEmptySourceButRequiresSingleFinalDurablePoint(t *testing.T) {
	valid := summaryJSON()
	if _, e := parseSummary([]byte(valid)); e != nil {
		t.Fatal("empty source is a valid backup", e)
	}
	for _, raw := range []string{valid + "\n" + valid, valid + "\n" + `{"message_type":"status"}`, strings.Replace(valid, `"message_type":"summary"`, `"message_type":"summary","message_type":"status"`, 1), strings.Replace(valid, `"total_duration":1`, `"total_duration":-1`, 1), strings.Replace(valid, `"snapshot_id"`, `"dry_run":true,"snapshot_id"`, 1), strings.Replace(valid, strings.Repeat("a", 64), "abc", 1), strings.Repeat("x", 65<<10)} {
		if _, e := parseSummary([]byte(raw)); e == nil {
			t.Fatal("untrusted output accepted")
		}
	}
}
func TestTagsNeverAcceptForeignOrDuplicateIdentity(t *testing.T) {
	tags := executionTags(strings.Repeat("a", 32), "daily", "job", strings.Repeat("b", 32))
	i, p, j, e, err := executionFromTags(tags)
	if err != nil || i != strings.Repeat("a", 32) || p != "daily" || j != "job" || e != strings.Repeat("b", 32) {
		t.Fatal("roundtrip failed")
	}
	for _, bad := range [][]string{append(tags, "extra:x"), {tags[0], tags[0], tags[2], tags[3]}, {tags[0], "ubos-policy:../escape", tags[2], tags[3]}} {
		if _, _, _, _, err := executionFromTags(bad); err == nil {
			t.Fatal("bad tags accepted")
		}
	}
}
