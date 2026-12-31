package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"ur-backupos/internal/poolusage"
)

type fakeEngine struct {
	quota map[string]uint64
	calls int
	fail  bool
}

func (f *fakeEngine) SetBucketQuota(_ context.Context, b string, q uint64) error {
	f.calls++
	if f.fail {
		return errors.New("HTTP 500")
	}
	f.quota[b] = q
	return nil
}
func (f *fakeEngine) ClearBucketQuota(_ context.Context, b string) error {
	f.calls++
	delete(f.quota, b)
	return nil
}
func (f *fakeEngine) BucketQuota(_ context.Context, b string) (uint64, error) { return f.quota[b], nil }

func handle(t *testing.T, e *fakeEngine, req string) (int, status, bool) {
	t.Helper()
	dir := t.TempDir()
	rp, sp := filepath.Join(dir, "request.json"), filepath.Join(dir, "status.json")
	os.WriteFile(rp, []byte(req), 0o600)
	code := run([]string{"handle", rp, sp, "https://127.0.0.1:9120", "/ca.pem", "/key"}, func(string, string, string) (engine, error) { return e, nil }, io.Discard)
	var st status
	data, _ := os.ReadFile(sp)
	json.Unmarshal(data, &st)
	_, err := os.Stat(rp)
	return code, st, os.IsNotExist(err)
}

func TestQuotaHelperSetsClearsAndVerifies(t *testing.T) {
	e := &fakeEngine{quota: map[string]uint64{}}
	code, st, consumed := handle(t, e, `{"action":"set","bucket":"ubos-alpha","quota_bytes":2000000000000,"requested_at":"2026-12-19T20:00:00Z"}`)
	if code != 0 || st.State != "done" || e.quota["ubos-alpha"] != 2e12 || !consumed {
		t.Fatalf("set: %d %+v %v", code, st, e.quota)
	}
	code, st, _ = handle(t, e, `{"action":"clear","bucket":"ubos-alpha","quota_bytes":0,"requested_at":"2026-12-19T20:00:00Z"}`)
	if code != 0 || st.State != "done" || e.quota["ubos-alpha"] != 0 {
		t.Fatalf("clear: %d %+v", code, st)
	}
}

func TestQuotaHelperRefusesBadRequestsBeforeTheEngine(t *testing.T) {
	e := &fakeEngine{quota: map[string]uint64{}}
	for _, req := range []string{
		`{"action":"set","bucket":"UBOS","quota_bytes":2000000000000,"requested_at":"2026-12-19T20:00:00Z"}`,
		`{"action":"set","bucket":"ubos-a","quota_bytes":5,"requested_at":"2026-12-19T20:00:00Z"}`,
		`{"action":"clear","bucket":"ubos-a","quota_bytes":5,"requested_at":"2026-12-19T20:00:00Z"}`,
		`{"action":"delete","bucket":"ubos-a","quota_bytes":0,"requested_at":"2026-12-19T20:00:00Z"}`,
		`{"action":"set","bucket":"ubos-a","quota_bytes":2000000000000,"requested_at":"2026-12-19T20:00:00Z","extra":1}`,
	} {
		if code, st, _ := handle(t, e, req); code != 1 || st.State != "failed" {
			t.Fatalf("%s: %d %+v", req, code, st)
		}
	}
	if e.calls != 0 {
		t.Fatalf("engine called %d times", e.calls)
	}
	e.fail = true
	if code, st, _ := handle(t, e, `{"action":"set","bucket":"ubos-a","quota_bytes":2000000000000,"requested_at":"2026-12-19T20:00:00Z"}`); code != 1 || st.Error == "" {
		t.Fatalf("engine failure: %d %+v", code, st)
	}
}

func (f *fakeEngine) SourceBuckets(context.Context) ([]poolusage.Bucket, error) {
	if f.fail {
		return nil, errors.New("HTTP 500")
	}
	var out []poolusage.Bucket
	for name, quota := range f.quota {
		out = append(out, poolusage.Bucket{Name: name, QuotaBytes: &quota})
	}
	return out, nil
}

func TestUsageIsWrittenAndAFailureKeepsTheLastRound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "status.json")
	e := &fakeEngine{quota: map[string]uint64{"ubos-s-alpha": 2e10}}
	usage := func() int {
		return run([]string{"usage", path, "https://127.0.0.1:9120", "/ca.pem", "/key"}, func(string, string, string) (engine, error) { return e, nil }, io.Discard)
	}
	if code := usage(); code != 0 || e.calls != 0 {
		t.Fatal(code, e.calls)
	}
	e.fail = true
	if code := usage(); code != 1 {
		t.Fatal(code)
	}
	s, err := poolusage.Read(path, time.Now())
	if err != nil || len(s.Buckets) != 1 || *s.Buckets[0].QuotaBytes != 2e10 {
		t.Fatal(s, err)
	}
	if _, err = poolusage.Read(path, time.Now().Add(3*time.Hour)); err == nil {
		t.Fatal("old measurement accepted")
	}
}
