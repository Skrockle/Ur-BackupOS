package monitoring

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
)

type sourceFunc func() Snapshot

func (f sourceFunc) Snapshot() Snapshot { return f() }

func gather(t *testing.T, source SnapshotSource) map[string]*dto.MetricFamily {
	t.Helper()
	registry := prometheus.NewPedanticRegistry()
	if err := registry.Register(newCollector(source)); err != nil {
		t.Fatal(err)
	}
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]*dto.MetricFamily)
	for _, family := range families {
		if family.GetHelp() == "" || family.GetType() != dto.MetricType_GAUGE {
			t.Fatalf("invalid descriptor: %s", family.GetName())
		}
		for _, metric := range family.Metric {
			if metric.TimestampMs != nil {
				t.Fatal("explicit sample timestamp")
			}
			for _, label := range metric.Label {
				if label.GetName() != "policy_id" && label.GetName() != "target_id" && label.GetName() != "kind" {
					t.Fatal("unexpected label")
				}
			}
		}
		out[family.GetName()] = family
	}
	return out
}

func TestCollectorSnapshotReadOnceAndFamilies(t *testing.T) {
	var calls atomic.Int32
	s := fixture()
	families := gather(t, sourceFunc(func() Snapshot { calls.Add(1); return s }))
	if calls.Load() != 1 {
		t.Fatalf("snapshot read %d times", calls.Load())
	}
	if len(families) != 13 {
		t.Fatalf("expected 13 families, got %d", len(families))
	}
	for _, name := range []string{"archive_last_success_timestamp_seconds", "archive_pending_points", "archive_oldest_pending_timestamp_seconds"} {
		family := families["urbackupos_"+name]
		if family == nil || len(family.Metric) != 2 {
			t.Fatalf("wrong archive series: %s", name)
		}
		for _, metric := range family.Metric {
			for _, label := range metric.Label {
				if label.GetValue() == "t1" {
					t.Fatal("local target emitted archive metric")
				}
			}
		}
	}
	if got := families["urbackupos_backup_last_success_timestamp_seconds"].Metric[0].Gauge.GetValue(); got != float64(s.Policies[0].LastBackupSuccess.Unix()) {
		t.Fatal("wrong backup time")
	}
	if got := families["urbackupos_rpo_target_seconds"].Metric[0].Gauge.GetValue(); got != 3600 {
		t.Fatal("wrong RPO unit")
	}
	checks := families["urbackupos_repository_check_last_success_timestamp_seconds"]
	if len(checks.Metric) != 6 {
		t.Fatal("check kinds not separate")
	}
	for _, metric := range checks.Metric {
		if metric.Gauge.GetValue() != 0 {
			t.Fatal("never-successful check must export zero")
		}
	}
}

func TestCollectorInvalidAndRemovedObjects(t *testing.T) {
	store := NewStore()
	if len(gather(t, store)) != 2 {
		t.Fatal("initial invalid snapshot emitted business metrics")
	}
	if err := store.Publish(fixture()); err != nil {
		t.Fatal(err)
	}
	bad := fixture()
	bad.Targets[0].ID = "SECRET_MARKER/path"
	if err := store.Publish(bad); err == nil {
		t.Fatal("bad snapshot accepted")
	}
	families := gather(t, store)
	if len(families) != 2 || families["urbackupos_metrics_snapshot_valid"].Metric[0].Gauge.GetValue() != 0 {
		t.Fatal("invalid snapshot appeared healthy")
	}
	if families["urbackupos_metrics_snapshot_timestamp_seconds"].Metric[0].Gauge.GetValue() != float64(fixture().ObservedAt.Unix()) {
		t.Fatal("last successful time lost")
	}
	// A source cannot bypass Store validation.
	if len(gather(t, sourceFunc(func() Snapshot { return bad }))) != 2 {
		t.Fatal("foreign source bypassed validation")
	}
	if err := store.Publish(Snapshot{Valid: true, ObservedAt: fixture().ObservedAt}); err != nil {
		t.Fatal(err)
	}
	if len(gather(t, store)) != 4 {
		t.Fatal("removed objects retained series")
	}
}

func TestCollectorMaximumSeriesAndExposition(t *testing.T) {
	s := maximumFixture()
	families := gather(t, sourceFunc(func() Snapshot { return s }))
	series := 0
	for _, family := range families {
		series += len(family.Metric)
	}
	if series != 7172 || series > 20000 {
		t.Fatalf("series bound changed: %d", series)
	}
	registry := prometheus.NewRegistry()
	registry.MustRegister(newCollector(NewStore()))
	err := testutil.GatherAndCompare(registry, strings.NewReader(`# HELP urbackupos_metrics_snapshot_valid Whether the latest business snapshot is valid.
# TYPE urbackupos_metrics_snapshot_valid gauge
urbackupos_metrics_snapshot_valid 0
# HELP urbackupos_metrics_snapshot_timestamp_seconds Unix time of the last successfully observed business snapshot.
# TYPE urbackupos_metrics_snapshot_timestamp_seconds gauge
urbackupos_metrics_snapshot_timestamp_seconds 0
`))
	if err != nil {
		t.Fatal(err)
	}
}

func TestForeignSourcesCannotBypassObjectLimits(t *testing.T) {
	for _, mutate := range []func(*Snapshot){
		func(s *Snapshot) { s.Policies = make([]Policy, 257) },
		func(s *Snapshot) { s.Targets = make([]Target, 257) },
		func(s *Snapshot) { s.Points = make([]PointState, 1025) },
	} {
		s := fixture()
		mutate(&s)
		families := gather(t, sourceFunc(func() Snapshot { return s }))
		if len(families) != 2 || families["urbackupos_metrics_snapshot_valid"].Metric[0].Gauge.GetValue() != 0 || families["urbackupos_metrics_snapshot_timestamp_seconds"].Metric[0].Gauge.GetValue() != 0 {
			t.Fatal("oversized source emitted or freshened business data")
		}
	}
}

func TestTimestampPreservesFractionWithoutUnixNanoOverflow(t *testing.T) {
	s := Snapshot{Valid: true, ObservedAt: time.Date(2300, 1, 1, 0, 0, 0, 500000000, time.UTC)}
	families := gather(t, sourceFunc(func() Snapshot { return s }))
	want := float64(s.ObservedAt.Unix()) + .5
	if got := families["urbackupos_metrics_snapshot_timestamp_seconds"].Metric[0].Gauge.GetValue(); got != want {
		t.Fatal("timestamp overflow or lost fraction")
	}
}
