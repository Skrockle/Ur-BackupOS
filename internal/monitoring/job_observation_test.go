package monitoring

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestJobObservationInvalidatesCountsWithoutRefreshingTimestamp(t *testing.T) {
	s := NewStore()
	h, e := NewHandler(s)
	if e != nil {
		t.Fatal(e)
	}
	scrape := func() string {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
		return w.Body.String()
	}
	at := time.Unix(1900000000, 0).UTC()
	s.ObserveJobs(at, JobCounts{Queued: 1, Succeeded: 3}, true)
	good := scrape()
	if !strings.Contains(good, `urbackupos_job_state_count{state="succeeded"} 3`) || !strings.Contains(good, "urbackupos_jobs_snapshot_valid 1") {
		t.Fatal("valid observation not exposed")
	}
	s.ObserveJobs(at.Add(time.Second), JobCounts{}, false)
	invalid := scrape()
	if strings.Contains(invalid, "urbackupos_job_state_count") || !strings.Contains(invalid, "urbackupos_jobs_snapshot_valid 0\n") || s.Snapshot().jobObservation.at != at {
		t.Fatal("invalid observation exposed stale counts or changed time")
	}
	s.ObserveJobs(at, JobCounts{Succeeded: 4}, true)
	if strings.Contains(scrape(), "urbackupos_job_state_count") {
		t.Fatal("replayed timestamp restored a valid sample")
	}
	s.ObserveJobs(at.Add(time.Second), JobCounts{Queued: 4096, Running: 1}, true)
	if strings.Contains(scrape(), "urbackupos_job_state_count") {
		t.Fatal("over-budget counts were accepted")
	}
	s.ObserveJobs(at.Add(2*time.Second), JobCounts{}, true)
	if !strings.Contains(scrape(), `urbackupos_job_state_count{state="succeeded"} 0`) {
		t.Fatal("fresh empty snapshot remained invalid")
	}
}
