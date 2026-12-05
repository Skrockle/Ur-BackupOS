package hostmetrics

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const fixture = `# TYPE node_cpu_seconds_total counter
node_cpu_seconds_total{cpu="0",mode="idle"} %[1]d
node_cpu_seconds_total{cpu="0",mode="user"} %[2]d
node_cpu_seconds_total{cpu="1",mode="iowait"} 0
node_cpu_seconds_total{cpu="1",mode="system"} %[3]d
node_memory_MemTotal_bytes 8000000000
node_memory_MemAvailable_bytes 2000000000
node_load1 0.5
node_network_receive_bytes_total{device="eth0"} %[4]d
node_network_receive_bytes_total{device="lo"} 999999999
node_network_transmit_bytes_total{device="eth0"} %[5]d
node_disk_read_bytes_total{device="sda"} %[4]d
node_disk_read_bytes_total{device="sda1"} 777777777
node_disk_written_bytes_total{device="sda"} 10
node_filesystem_size_bytes{mountpoint="/"} 1000
node_filesystem_size_bytes{mountpoint="/boot"} 5
node_filesystem_avail_bytes{mountpoint="/"} 400
node_pressure_io_waiting_seconds_total %[6]d
`

func body(idle, user, system, rx, tx, wait int) string {
	return fmt.Sprintf(fixture, idle, user, system, rx, tx, wait)
}

func TestParseSumsAllowlistedMetricsAndIgnoresVirtualDevices(t *testing.T) {
	raw, err := Parse(strings.NewReader(body(100, 20, 30, 1000, 500, 1)), time.Unix(0, 0))
	if err != nil {
		t.Fatal(err)
	}
	if *raw.CPUTotal != 150 || *raw.CPUIdle != 100 || *raw.NetRx != 1000 || *raw.DiskRead != 1000 || *raw.RootSize != 1000 || *raw.RootAvail != 400 {
		t.Fatalf("unexpected parse: cpu %v/%v rx %v disk %v root %v/%v", *raw.CPUTotal, *raw.CPUIdle, *raw.NetRx, *raw.DiskRead, *raw.RootSize, *raw.RootAvail)
	}
	if raw.SwapTotal != nil || raw.BootTime != nil {
		t.Fatal("missing metrics must stay unknown, not zero")
	}
}

func TestParseRejectsGarbageAndEmptyHostData(t *testing.T) {
	for _, in := range []string{"not metrics {{{", "# TYPE other counter\nother 1\n", ""} {
		if _, err := Parse(strings.NewReader(in), time.Now()); err == nil {
			t.Fatalf("accepted %q", in)
		}
	}
}

func TestDeriveRatesAndCounterReset(t *testing.T) {
	a, _ := Parse(strings.NewReader(body(100, 20, 30, 1000, 500, 1)), time.Unix(0, 0))
	b, _ := Parse(strings.NewReader(body(160, 50, 60, 4000, 800, 2)), time.Unix(30, 0))
	p := derive(a, b)
	if p.CPUPercent == nil || int(*p.CPUPercent) != 50 {
		t.Fatalf("cpu %v", p.CPUPercent)
	}
	if p.NetRxBps == nil || *p.NetRxBps != 100 || p.MemUsedPercent == nil || *p.MemUsedPercent != 75 {
		t.Fatalf("rates %v %v", p.NetRxBps, p.MemUsedPercent)
	}
	reset, _ := Parse(strings.NewReader(body(5, 1, 1, 10, 10, 0)), time.Unix(60, 0))
	if q := derive(b, reset); q.NetRxBps != nil || q.CPUPercent != nil || q.IOWaitPercent != nil {
		t.Fatal("counter reset must yield unknown, not a negative or invented rate")
	}
}

func TestSamplerKeepsBoundedHistoryAndMarksOutage(t *testing.T) {
	var n atomic.Int64
	var down atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "x", http.StatusInternalServerError)
			return
		}
		i := int(n.Add(1))
		fmt.Fprint(w, body(100+i*10, i*5, i*5, 1000*i, 100*i, i))
	}))
	defer srv.Close()
	s := NewSampler(srv.URL, srv.Client())
	clock := time.Unix(0, 0)
	s.now = func() time.Time { clock = clock.Add(Interval); return clock }
	for i := 0; i < Capacity+10; i++ {
		if err := s.Poll(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	v := s.View()
	if len(v.History) != Capacity || v.Stale || v.Latest == nil {
		t.Fatalf("history %d stale %v", len(v.History), v.Stale)
	}
	down.Store(true)
	if s.Poll(context.Background()) == nil {
		t.Fatal("error status accepted")
	}
	if v = s.View(); !v.Stale || v.Latest == nil {
		t.Fatal("outage must mark data stale but keep the last observation visible as stale")
	}
}
