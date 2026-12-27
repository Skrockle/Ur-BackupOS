package server

import (
	"strings"
	"testing"
	"time"

	"ur-backupos/internal/state"
)

func TestBackupStatsAreShownOrUnknownNeverZero(t *testing.T) {
	v := browserView{Language: "de"}
	at := time.Now().Unix()
	for _, c := range []struct {
		stats state.BackupStats
		want  string
	}{
		{state.BackupStats{}, "Größe und Dauer unbekannt"},
		{state.BackupStats{StartedAt: at, EndedAt: at - 1, TotalBytes: 5}, "Größe und Dauer unbekannt"},
		{state.BackupStats{StartedAt: at, EndedAt: at}, "0 B, 0 B neu gespeichert, 0 s"},
		{state.BackupStats{StartedAt: at - 125, EndedAt: at, TotalBytes: 2_500, AddedBytes: 999}, "2,5 KB, 999 B neu gespeichert, 2 min 5 s"},
		{state.BackupStats{StartedAt: at - 90000, EndedAt: at, TotalBytes: 3_400_000_000_000_000, AddedBytes: 1_000_000}, "3,4 PB, 1,0 MB neu gespeichert, 25 h 0 min"},
	} {
		if got := v.backupStats(c.stats).text(v); got != c.want {
			t.Errorf("got %q, want %q", got, c.want)
		}
	}
	for _, j := range []state.Job{{Kind: "backup", State: "failed"}, {Kind: "archive", State: "succeeded"}, {Kind: "backup", State: "running"}} {
		if v.backupFacts(j) != nil {
			t.Error("values for", j.Kind, j.State)
		}
	}
}

func TestJobPageShowsBackupStats(t *testing.T) {
	f := nightsFixture(t, nil)
	admin := catalogBrowserLogin(t, f, "admin")
	for id, want := range map[string]string{"file-01-05": "<dt>Newly stored</dt><dd>3.1 GB</dd>", "db-01-05": "<dt>Newly stored</dt><dd>Unknown</dd>"} {
		if code, body := catalogBrowserCall(t, f, admin, "GET", "/admin/jobs/detail?id="+id, nil); code != 200 || !strings.Contains(body, want) {
			t.Error(id, code)
		}
	}
}
