package load

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"testing"
	"time"
)

func TestKernelSamplerDeltasMissingResetAndCache(t *testing.T) {
	now := time.Now()
	tick := 0
	missing := ""
	h := &hostSampler{now: func() time.Time { return now }, read: func(path string) ([]byte, error) {
		if path == missing {
			return nil, errors.New("unavailable")
		}
		switch path {
		case "/proc/stat":
			return []byte(fmt.Sprintf("cpu %d 0 0 %d 0 0 0 0 999 999\n", 100+tick*10, 100+tick*90)), nil
		case "/proc/meminfo":
			return []byte("MemTotal: 1000 kB\nMemAvailable: 600 kB\n"), nil
		case "/proc/pressure/io":
			return []byte("some avg10=1.00 avg60=0.00 avg300=0.00 total=100\nfull avg10=0.00 avg60=0.00 avg300=0.00 total=0\n"), nil
		case "/proc/net/dev":
			return []byte(fmt.Sprintf("eth0: %d 0 0 0 0 0 0 0 %d 0 0 0 0 0 0 0\n", 100+tick*100, 200+tick*100)), nil
		}
		return nil, errors.New("unexpected")
	}}
	if _, err := h.Sample(context.Background()); err == nil {
		t.Fatal("unprimed counters accepted")
	}
	now = now.Add(100 * time.Millisecond)
	if _, err := h.Sample(context.Background()); err == nil {
		t.Fatal("warmup should wait")
	}
	now = now.Add(-100 * time.Millisecond)
	now = now.Add(time.Second)
	tick = 1
	s, err := h.Sample(context.Background())
	if err != nil || s.CPU < 9.9 || s.CPU > 10.1 || s.Memory != 40 || s.NetworkBytesPerSecond != 200 || s.IOPressure != 1 {
		t.Fatal("bad native sample", s, err)
	}
	missing = "/proc/pressure/io"
	cached, err := h.Sample(context.Background())
	if err != nil || cached != s {
		t.Fatal("cache lost")
	}
	now = now.Add(time.Second)
	if _, err = h.Sample(context.Background()); err == nil {
		t.Fatal("missing PSI accepted")
	}
	missing = ""
	now = now.Add(time.Second)
	tick = 0
	if _, err = h.Sample(context.Background()); err == nil {
		t.Fatal("warmup bypass")
	}
	now = now.Add(time.Second)
	tick = 1
	if _, err = h.Sample(context.Background()); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	tick = 0
	if _, err = h.Sample(context.Background()); err == nil {
		t.Fatal("reset accepted")
	}
}

func TestNativeHostObservationReadOnly(t *testing.T) {
	if os.Getenv("URBACKUPOS_HOST_LOAD_TEST") != "1" || runtime.GOOS != "linux" {
		t.Skip("explicit read-only Linux probe")
	}
	source := NewHostSource()
	if _, err := os.Stat("/proc/pressure/io"); err != nil {
		sample, e := source.Sample(context.Background())
		if e == nil || sample.Valid {
			t.Fatal("missing PSI did not fail closed")
		}
		t.Log("native PSI unavailable; observation invalid and pool starts safely denied")
		return
	}
	_, _ = source.Sample(context.Background())
	time.Sleep(1100 * time.Millisecond)
	sample, err := source.Sample(context.Background())
	if err != nil || !sample.Valid {
		t.Fatal("host load unavailable", err)
	}
	t.Logf("native observation valid: CPU %.1f%%, memory %.1f%%, PSI IO %.2f%%, network %.0f B/s", sample.CPU, sample.Memory, sample.IOPressure, sample.NetworkBytesPerSecond)
}

func TestUnavailableCountersAreRateLimitedAcrossWorkers(t *testing.T) {
	now := time.Now()
	reads := 0
	h := &hostSampler{now: func() time.Time { return now }, read: func(string) ([]byte, error) { reads++; return nil, errors.New("unavailable") }}
	for i := 0; i < 10; i++ {
		if sample, err := h.Sample(context.Background()); err == nil || sample.Valid {
			t.Fatal("unavailable sampler admitted work")
		}
		now = now.Add(100 * time.Millisecond)
	}
	if reads != 1 {
		t.Fatalf("unavailable counters polled %d times in one second", reads)
	}
	_, _ = h.Sample(context.Background())
	if reads != 2 {
		t.Fatal("missing counters never reprobed")
	}
}
