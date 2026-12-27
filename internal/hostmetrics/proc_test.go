package hostmetrics

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func procFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLocalSamplerReadsTheKernel(t *testing.T) {
	dir, now := t.TempDir(), time.Unix(1000, 0)
	procFiles(t, dir, map[string]string{
		"stat":        "cpu  100 0 100 700 100 0 0 0 50 0\ncpu0 100 0 100 700 100 0 0 0 50 0\nbtime 900\n",
		"meminfo":     "MemTotal:       1000 kB\nMemFree:         100 kB\nMemAvailable:    250 kB\nSwapTotal:       0 kB\nSwapFree:        0 kB\n",
		"loadavg":     "0.50 0.40 0.30 1/200 4242\n",
		"net/dev":     "Inter-|   Receive  |  Transmit\n face |bytes packets errs drop fifo frame compressed multicast|bytes packets\n    lo: 999 1 0 0 0 0 0 0 999 1 0 0 0 0 0 0\n  eth0:1000 1 0 0 0 0 0 0 2000 1 0 0 0 0 0 0\n",
		"diskstats":   " 252 0 vda 1 0 100 0 1 0 200 0 0 0 0\n 252 1 vda1 1 0 100 0 1 0 200 0 0 0 0\n 253 0 dm-0 1 0 90 0 1 0 180 0 0 0 0\n 1 0 short\n",
		"pressure/io": "some avg10=0.00 avg60=0.00 avg300=0.00 total=1000000\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=5\n",
	})
	s := NewLocalSampler(Local{Proc: dir, Root: func() (uint64, uint64, error) { return 30, 100, nil }}, func() time.Time { return now })
	if err := s.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	if v := s.View(); len(v.History) != 0 || *v.Latest.MemTotal != 1000*1024 || *v.Latest.RootAvail != 70 || *v.Latest.BootTime != 900 || *v.Latest.Load15 != 0.3 {
		t.Fatalf("%+v", v.Latest)
	}
	now = now.Add(10 * time.Second)
	procFiles(t, dir, map[string]string{
		"stat":        "cpu  300 0 200 1300 200 0 0 0 50 0\nbtime 900\n",
		"net/dev":     "  eth0:2000 1 0 0 0 0 0 0 4000 1 0 0 0 0 0 0\n",
		"diskstats":   " 252 0 vda 1 0 300 0 1 0 600 0 0 0 0\n 252 1 vda1 1 0 300 0 1 0 600 0 0 0 0\n 253 0 dm-0 1 0 290 0 1 0 580 0 0 0 0\n 253 1 dm-1 1 0 5 0 1 0 5 0 0 0 0\n",
		"pressure/io": "some avg10=0.00 avg60=0.00 avg300=0.00 total=2000000\n",
	})
	if err := s.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	v := s.View()
	p := v.History[0]
	if math.Abs(*p.CPUPercent-30) > 1e-9 || *p.NetRxBps != 100 || *p.NetTxBps != 200 || *p.DiskReadBps != 200*512/10 || *p.DiskWriteBps != 400*512/10 || *p.IOWaitPercent != 10 || *p.MemUsedPercent != 75 {
		t.Fatalf("%v %v %v %v %v %v", *p.CPUPercent, *p.NetRxBps, *p.DiskReadBps, *p.DiskWriteBps, *p.IOWaitPercent, *p.MemUsedPercent)
	}
	if d := v.Devices["253:0"]; d.Read != 200*512/10 || d.Written != 400*512/10 {
		t.Fatal(v.Devices)
	}
	// A disk seen once, or replaced by one with lower counters, has no rate.
	if _, ok := v.Devices["253:1"]; ok {
		t.Fatal(v.Devices)
	}
	now = now.Add(10 * time.Second)
	procFiles(t, dir, map[string]string{"diskstats": " 253 0 dm-0 1 0 1 0 1 0 1 0 0 0 0\n"})
	if err := s.Poll(context.Background()); err != nil || len(s.View().Devices) != 0 {
		t.Fatal(err, s.View().Devices)
	}
}

func TestLocalSamplerKeepsMissingValuesUnknown(t *testing.T) {
	dir := t.TempDir()
	s := NewLocalSampler(Local{Proc: dir}, time.Now)
	if s.Poll(context.Background()) == nil || !s.View().Stale {
		t.Fatal("empty /proc accepted")
	}
	procFiles(t, dir, map[string]string{"meminfo": "MemTotal: 10 kB\nMemAvailable: many kB\n", "stat": "cpu 1 2\n", "loadavg": "x y z\n"})
	s = NewLocalSampler(Local{Proc: dir, Root: func() (uint64, uint64, error) { return 0, 0, errors.New("no") }}, time.Now)
	if err := s.Poll(context.Background()); err != nil {
		t.Fatal(err)
	}
	r := s.View().Latest
	if r.MemAvailable != nil || r.CPUTotal != nil || r.Load1 != nil || r.RootSize != nil || r.IOWaitingSeconds != nil || r.NetRx != nil || r.DiskRead != nil {
		t.Fatalf("%+v", r)
	}
}

func TestIOWaitWithoutPressureAccounting(t *testing.T) {
	dir := t.TempDir()
	procFiles(t, dir, map[string]string{"stat": "cpu  0 0 0 0 600 0 0 0 0 0\ncpu0 0 0 0 0 300 0 0 0 0 0\ncpu1 0 0 0 0 300 0 0 0 0 0\n"})
	r, err := Local{Proc: dir}.read(time.Unix(1000, 0))
	if err != nil || r.IOWaitingSeconds == nil || *r.IOWaitingSeconds != 3 {
		t.Fatalf("%v %v", r.IOWaitingSeconds, err)
	}
}
