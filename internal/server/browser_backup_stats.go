package server

import (
	"strconv"
	"time"

	"ur-backupos/internal/state"
)

// browserBackupStats is how the measured values of a backup are shown. Known
// is false for backups without values: they are unknown, never zero.
type browserBackupStats struct {
	Size, Added, Duration, Files string
	Known                        bool
}

func (v browserView) backupStats(s state.BackupStats) browserBackupStats {
	if !s.Known() {
		unknown := v.Text("Unbekannt")
		return browserBackupStats{Size: unknown, Added: unknown, Duration: unknown, Files: unknown}
	}
	return browserBackupStats{
		Size:     v.size(float64(s.TotalBytes)),
		Added:    v.size(float64(s.AddedBytes)),
		Duration: shortDuration(time.Duration(s.EndedAt-s.StartedAt) * time.Second),
		Files:    v.Number(s.Files),
		Known:    true,
	}
}

// text is the short form for the grid of nights.
func (s browserBackupStats) text(v browserView) string {
	if !s.Known {
		return v.Text("Größe und Dauer unbekannt")
	}
	return s.Size + ", " + s.Added + " " + v.Text("neu gespeichert") + ", " + s.Duration
}

// backupFacts are the lines of the job page: only a succeeded backup has them.
func (v browserView) backupFacts(j state.Job) []browserFact {
	if j.Kind != "backup" || j.State != "succeeded" {
		return nil
	}
	s := v.backupStats(j.Stats)
	return []browserFact{{Label: "Größe", Value: s.Size}, {Label: "Neu gespeichert", Value: s.Added}, {Label: "Dauer", Value: s.Duration}, {Label: "Dateien", Value: s.Files}}
}

// shortDuration names at most two units; they read the same in both languages.
func shortDuration(d time.Duration) string {
	hours, minutes, seconds := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	switch {
	case hours > 0:
		return strconv.Itoa(hours) + " h " + strconv.Itoa(minutes) + " min"
	case minutes > 0 && minutes < 10 && seconds > 0:
		return strconv.Itoa(minutes) + " min " + strconv.Itoa(seconds) + " s"
	case minutes > 0:
		return strconv.Itoa(minutes) + " min"
	}
	return strconv.Itoa(seconds) + " s"
}
