package server

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/state"
)

const (
	// nightCount is what a wide screen shows. The style sheet leaves out the
	// oldest nights on narrower ones: 21 below 1080 px, 10 below 760 px.
	nightCount = 30
	// secureFor is how old the last good backup of a plan may be.
	secureFor = 36 * time.Hour
	// maxNightMachines bounds the overview, the list of computers has the rest.
	maxNightMachines = 40
)

// visibleJob is a job of a plan the viewer may see.
type visibleJob struct {
	state.Job
	SourceID string
	Targets  []string
}

func visibleJobs(snapshot state.Snapshot, principal access.Principal) []visibleJob {
	policies := map[string]state.Policy{}
	for _, p := range snapshot.Policies {
		policies[p.ID] = p
	}
	var jobs []visibleJob
	for _, j := range snapshot.Jobs {
		p, ok := policies[j.PolicyID]
		if !ok {
			continue
		}
		targets := []string{p.TargetID}
		if j.ArchiveTargetID != "" {
			targets = append(targets, j.ArchiveTargetID)
		}
		if principal.Allows(access.ReadObject, access.Scope{SourceID: p.SourceID, RepositoryIDs: targets}) {
			jobs = append(jobs, visibleJob{j, p.SourceID, targets})
		}
	}
	return jobs
}

// nightJob is the outcome of one plan in one night: its last backup job.
// State is empty for a night without a recorded backup, which is neither a
// success nor a failure.
type nightJob struct {
	State    string // "", succeeded, failed, running, reconciling
	JobID    string
	At       int64 // end, UTC unix seconds; zero while it runs
	Cause    string
	Restored bool
	Stats    state.BackupStats
}

// machineNights is the history of one computer. Current names its state now.
type machineNights struct {
	ID, Kind string
	Nights   []nightJob
	Current  machineState
	LastOK   int64
	LastStat state.BackupStats // of the backup that ended at LastOK
	LastJob  string            // the job that explains Current
	Failed   int               // failed backups since the last good one
	Cause    string
}

type machineState string

const (
	machineSecured  machineState = "succeeded"
	machineRuns     machineState = "running"
	machineFailed   machineState = "failed"
	machineUnclear  machineState = "reconciling"
	machineOverdue  machineState = "overdue"  // scheduled, but the last good backup is too old
	machineOld      machineState = "old"      // the same without a schedule
	machineNoBackup machineState = "nobackup" // a plan without any good backup
	machineNoPlan   machineState = "noplan"
)

// nightKey is the evening of a moment: a night lasts from noon to noon.
func nightKey(at time.Time, zone *time.Location) time.Time {
	local := at.In(zone)
	day := local.Day()
	if local.Hour() < 12 {
		day--
	}
	return time.Date(local.Year(), local.Month(), day, 0, 0, 0, 0, time.UTC)
}

func nightRank(state string) int {
	return slices.Index([]string{"", "succeeded", "running", "reconciling", "failed"}, state)
}

func machineRank(s machineState) int {
	return slices.Index([]machineState{machineSecured, machineOld, machineRuns, machineNoPlan, machineNoBackup, machineOverdue, machineUnclear, machineFailed}, s)
}

// nightHistory sorts the backup jobs of every source into nights. With several
// plans the worst outcome of a night counts, for each plan its last one.
// scheduled names the plans with a time table.
func nightHistory(sources []state.Source, policies []state.Policy, jobs []visibleJob, restored, scheduled map[string]bool, now time.Time, zone *time.Location) ([]time.Time, []machineNights) {
	if zone == nil {
		zone = time.UTC
	}
	last := nightKey(now, zone)
	begun := now.In(zone).Hour() < 12 // after noon the new night is shown once it has a job
	for _, j := range jobs {
		begun = begun || j.Kind == "backup" && (j.State == "running" || j.FinishedAt > 0 && nightKey(time.Unix(j.FinishedAt, 0), zone).Equal(last))
	}
	if !begun {
		last = last.AddDate(0, 0, -1)
	}
	nights := make([]time.Time, nightCount)
	for i := range nights {
		nights[i] = last.AddDate(0, 0, i-nightCount+1)
	}
	byPolicy := map[string][]visibleJob{}
	for _, j := range jobs {
		if j.Kind == "backup" {
			byPolicy[j.PolicyID] = append(byPolicy[j.PolicyID], j)
		}
	}
	var out []machineNights
	for _, source := range sources {
		m := machineNights{ID: source.ID, Kind: source.Kind, Nights: make([]nightJob, nightCount), Current: machineNoPlan}
		first := true
		for _, p := range policies {
			if p.SourceID != source.ID {
				continue
			}
			plan := planNights(byPolicy[p.ID], nights, restored, scheduled[p.ID], now, zone)
			for i, night := range plan.Nights {
				if nightRank(night.State) > nightRank(m.Nights[i].State) {
					m.Nights[i] = night
				}
			}
			// The computer is as well off as its worst plan.
			if first || machineRank(plan.Current) > machineRank(m.Current) {
				m.Current, m.LastJob, m.Failed, m.Cause, m.LastOK, m.LastStat = plan.Current, plan.LastJob, plan.Failed, plan.Cause, plan.LastOK, plan.LastStat
			}
			first = false
		}
		out = append(out, m)
	}
	return nights, out
}

func planNights(jobs []visibleJob, nights []time.Time, restored map[string]bool, scheduled bool, now time.Time, zone *time.Location) machineNights {
	m := machineNights{Nights: make([]nightJob, len(nights)), Current: machineNoBackup}
	ended := []visibleJob{}
	for _, j := range jobs {
		switch j.State {
		case "running", "reconciling":
			// Neither has an end: they belong to the current night.
			if s := machineState(j.State); m.Current == machineNoBackup || machineRank(s) > machineRank(m.Current) {
				m.Current, m.LastJob = s, j.ID
			}
		case "succeeded", "failed":
			ended = append(ended, j)
		}
	}
	slices.SortFunc(ended, func(a, b visibleJob) int {
		return cmp.Or(cmp.Compare(a.FinishedAt, b.FinishedAt), strings.Compare(a.ID, b.ID))
	})
	for _, j := range ended {
		if j.State == "succeeded" {
			m.LastOK, m.LastStat, m.Failed = max(m.LastOK, j.FinishedAt), j.Stats, 0
		} else {
			m.Failed++
		}
		if j.FinishedAt <= 0 {
			continue // ended before the store recorded times: unknown night
		}
		if i := slices.IndexFunc(nights, nightKey(time.Unix(j.FinishedAt, 0), zone).Equal); i >= 0 {
			m.Nights[i] = nightJob{State: j.State, JobID: j.ID, At: j.FinishedAt, Cause: j.FailureClass, Restored: restored[j.ID] || m.Nights[i].Restored, Stats: j.Stats}
		}
	}
	if m.Current != machineNoBackup {
		m.Nights[len(nights)-1] = nightJob{State: string(m.Current), JobID: m.LastJob}
		return m
	}
	if len(ended) == 0 {
		return m
	}
	final := ended[len(ended)-1]
	m.LastJob = final.ID
	switch {
	case final.State == "failed":
		m.Current, m.Cause = machineFailed, final.FailureClass
	case m.LastOK > 0 && now.Sub(time.Unix(m.LastOK, 0)) > secureFor:
		m.Current = machineOld
		if scheduled {
			m.Current = machineOverdue
		}
	default:
		m.Current = machineSecured
	}
	return m
}
