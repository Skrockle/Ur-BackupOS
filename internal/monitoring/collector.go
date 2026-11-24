package monitoring

import (
	"time"

	"github.com/prometheus/client_golang/prometheus"
)

type metricDefinition struct {
	name, help string
	labels     []string
}

var definitions = []metricDefinition{
	{"metrics_snapshot_timestamp_seconds", "Unix time of the last successfully observed business snapshot.", nil},
	{"metrics_snapshot_valid", "Whether the latest business snapshot is valid.", nil},
	{"backup_last_success_timestamp_seconds", "Unix time of the last confirmed local backup completion.", []string{"policy_id"}},
	{"agent_last_seen_timestamp_seconds", "Unix time of the last authenticated agent status.", []string{"policy_id"}},
	{"recovery_point_timestamp_seconds", "Source consistency time of the newest fully available recovery point.", []string{"policy_id", "target_id"}},
	{"rpo_target_seconds", "Configured maximum age of a usable recovery point.", []string{"policy_id", "target_id"}},
	{"restore_test_last_success_timestamp_seconds", "Unix time of the last successful isolated restore test.", []string{"policy_id", "target_id"}},
	{"archive_last_success_timestamp_seconds", "Unix time of the last confirmed archive copy completion.", []string{"policy_id", "target_id"}},
	{"archive_pending_points", "Number of required archive points not yet confirmed complete.", []string{"policy_id", "target_id"}},
	{"archive_oldest_pending_timestamp_seconds", "Source consistency time of the oldest pending archive point.", []string{"policy_id", "target_id"}},
	{"repository_check_last_success_timestamp_seconds", "Unix time of the last successful repository check by kind.", []string{"target_id", "kind"}},
	{"jobs_snapshot_timestamp_seconds", "Unix time of the last successfully observed persistent job counts.", nil},
	{"jobs_snapshot_valid", "Whether the latest persistent job observation is valid.", nil},
	{"job_state_count", "Number of persisted job rows in a fixed state; not a backend-health check.", []string{"state"}},
	{"jobs_running", "Number of business jobs currently known to be running.", nil},
	{"jobs_failed", "Number of unresolved failed business jobs.", nil},
}

type collector struct {
	source SnapshotSource
	desc   map[string]*prometheus.Desc
}

func newCollector(source SnapshotSource) *collector {
	c := &collector{source: source, desc: make(map[string]*prometheus.Desc, len(definitions))}
	for _, d := range definitions {
		c.desc[d.name] = prometheus.NewDesc("urbackupos_"+d.name, d.help, d.labels, nil)
	}
	return c
}

func (c *collector) Describe(ch chan<- *prometheus.Desc) {
	for _, d := range definitions {
		ch <- c.desc[d.name]
	}
}

func timestamp(value time.Time) float64 {
	if value.IsZero() {
		return 0
	}
	return float64(value.Unix()) + float64(value.Nanosecond())/1e9
}

func (c *collector) Collect(ch chan<- prometheus.Metric) {
	s := c.source.Snapshot() // Exactly one coherent read per collection.
	jobs := s.jobObservation
	if err := validateSnapshot(s); err != nil {
		previous := time.Time{}
		// Store invalidation retains only a diagnostic timestamp. A malformed
		// supposedly valid source cannot refresh that timestamp on failure.
		if !s.Valid && s.ObservedAt.After(time.Unix(0, 0)) {
			previous = s.ObservedAt
		}
		s = Snapshot{ObservedAt: previous}
	}
	emit := func(name string, value float64, labels ...string) {
		ch <- prometheus.MustNewConstMetric(c.desc[name], prometheus.GaugeValue, value, labels...)
	}
	emit("metrics_snapshot_timestamp_seconds", timestamp(s.ObservedAt))
	valid := 0.0
	if s.Valid {
		valid = 1
	}
	emit("metrics_snapshot_valid", valid)
	if jobs.configured {
		emit("jobs_snapshot_timestamp_seconds", timestamp(jobs.at))
		if jobs.valid {
			emit("jobs_snapshot_valid", 1)
			emit("job_state_count", float64(jobs.counts.Queued), "queued")
			emit("job_state_count", float64(jobs.counts.Running), "running")
			emit("job_state_count", float64(jobs.counts.Reconciling), "reconciling")
			emit("job_state_count", float64(jobs.counts.Succeeded), "succeeded")
			emit("job_state_count", float64(jobs.counts.Failed), "failed")
		} else {
			emit("jobs_snapshot_valid", 0)
		}
	}
	if !s.Valid {
		return
	}
	for _, p := range s.Policies {
		emit("backup_last_success_timestamp_seconds", timestamp(p.LastBackupSuccess), p.ID)
		emit("agent_last_seen_timestamp_seconds", timestamp(p.LastAgentSeen), p.ID)
	}
	targets := make(map[string]TargetKind, len(s.Targets))
	for _, target := range s.Targets {
		targets[target.ID] = target.Kind
		for _, check := range target.Checks {
			emit("repository_check_last_success_timestamp_seconds", timestamp(check.LastSuccess), target.ID, string(check.Kind))
		}
	}
	for _, point := range s.Points {
		emit("recovery_point_timestamp_seconds", timestamp(point.RecoveryPoint), point.PolicyID, point.TargetID)
		emit("rpo_target_seconds", point.RPOTarget.Seconds(), point.PolicyID, point.TargetID)
		emit("restore_test_last_success_timestamp_seconds", timestamp(point.LastRestoreTest), point.PolicyID, point.TargetID)
		if targets[point.TargetID] != Local {
			emit("archive_last_success_timestamp_seconds", timestamp(point.LastArchiveSuccess), point.PolicyID, point.TargetID)
			emit("archive_pending_points", float64(point.PendingPoints), point.PolicyID, point.TargetID)
			emit("archive_oldest_pending_timestamp_seconds", timestamp(point.OldestPending), point.PolicyID, point.TargetID)
		}
	}
	emit("jobs_running", float64(s.JobsRunning))
	emit("jobs_failed", float64(s.JobsFailed))
}
