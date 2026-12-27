package restic

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"ur-backupos/internal/backuptags"
	"ur-backupos/internal/state"
)

func TestCompletionReadsStatsAndNeverFailsOnThem(t *testing.T) {
	instance, execution := strings.Repeat("a", 32), strings.Repeat("c", 32)
	b := Binding{PolicyID: "daily", SourceID: "source", SourcePath: "/srv/data"}
	tags, err := backuptags.New(instance, "daily", "job", execution)
	if err != nil {
		t.Fatal(err)
	}
	id, digest := strings.Repeat("d", 64), strings.Repeat("e", 64)
	const good = `{"backup_start":"2026-12-27T02:00:00.5+01:00","backup_end":"2026-12-27T01:14:30.25Z","files_new":2,"data_added":900,"data_added_packed":700,"total_files_processed":3,"total_bytes_processed":5000}`
	with := func(old, new string) string { return strings.Replace(good, old, new, 1) }
	known := state.BackupStats{StartedAt: 1798333200, EndedAt: 1798334070, TotalBytes: 5000, AddedBytes: 700, Files: 3}
	for name, tc := range map[string]struct {
		summary string
		want    state.BackupStats
	}{
		"valid":            {good, known},
		"no summary":       {"", state.BackupStats{}},
		"null":             {"null", state.BackupStats{}},
		"other type":       {`"text"`, state.BackupStats{}},
		"missing size":     {with(`,"total_bytes_processed":5000`, ""), state.BackupStats{}},
		"missing end":      {with(`"backup_end":"2026-12-27T01:14:30.25Z",`, ""), state.BackupStats{}},
		"negative":         {with(`"data_added_packed":700`, `"data_added_packed":-1`), state.BackupStats{}},
		"beyond int64":     {with(`:5000`, `:9223372036854775808`), state.BackupStats{}},
		"fraction":         {with(`:5000`, `:5000.5`), state.BackupStats{}},
		"end before start": {with(`T01:14:30.25Z`, `T00:14:30.25Z`), state.BackupStats{}},
		"no time":          {with(`2026-12-27T01:14:30.25Z`, `soon`), state.BackupStats{}},
	} {
		t.Run(name, func(t *testing.T) {
			point := agentCompletionSnapshot(id, "source", "/srv/data", tags)
			point.Summary = json.RawMessage(tc.summary)
			data, err := json.Marshal([]Snapshot{point})
			if err != nil {
				t.Fatal(err)
			}
			points, err := parseSnapshots(data)
			if err != nil {
				t.Fatal("point rejected because of its statistics:", err)
			}
			got, err := verifyAgentSnapshot(instance, b, "job", execution, points, map[string]string{id: digest})
			if err != nil || got.SnapshotID != id || got.Stats != tc.want {
				t.Fatalf("%+v %v", got, err)
			}
		})
	}
}

// Ten years of daily backups leave 7300 snapshots, data and manifest.
func TestSnapshotListOfTenYears(t *testing.T) {
	tags, err := backuptags.New(strings.Repeat("a", 32), "daily", "job", strings.Repeat("c", 32))
	if err != nil {
		t.Fatal(err)
	}
	list := func(n int) []byte {
		points := make([]Snapshot, n)
		for i := range points {
			points[i] = agentCompletionSnapshot(fmt.Sprintf("%064x", i+1), "source", "/srv/data", tags)
			points[i].Summary = json.RawMessage(`{"pad":"` + strings.Repeat("x", 600) + `"}`)
		}
		data, err := json.Marshal(points)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	data := list(7300)
	var out boundedOutput
	out.limit = maxSnapshotOutput
	if _, err := out.Write(data); err != nil {
		t.Fatal("output cut off at", len(data))
	}
	if digests, err := snapshotRawDigests(data); err != nil || len(digests) != 7300 {
		t.Fatal(len(digests), err)
	}
	if _, err := parseSnapshots(list(maxSnapshots + 1)); err == nil {
		t.Fatal("unbounded list accepted")
	}
}
