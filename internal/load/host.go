package load

import (
	"context"
	"errors"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Source interface {
	Sample(context.Context) (Sample, error)
}
type hostCounters struct {
	at               time.Time
	cpu              [8]uint64
	network          uint64
	memory, pressure float64
}
type hostSampler struct {
	mu            sync.Mutex
	previous      *hostCounters
	cached        Sample
	unavailableAt time.Time
	read          func(string) ([]byte, error)
	now           func() time.Time
}

func boundedKernelRead(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 128*1024+1))
	if err != nil || len(b) > 128*1024 {
		return nil, errors.New("host observation unavailable")
	}
	return b, nil
}
func (h *hostSampler) Sample(ctx context.Context) (Sample, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return Sample{}, err
	}
	now := h.now()
	if !h.cached.At.IsZero() && now.Sub(h.cached.At) >= 0 && now.Sub(h.cached.At) < time.Second {
		return h.cached, nil
	}
	if h.previous != nil && now.Sub(h.previous.at) >= 0 && now.Sub(h.previous.at) < time.Second {
		return Sample{}, errors.New("host observation warming up")
	}
	if !h.unavailableAt.IsZero() && now.Sub(h.unavailableAt) >= 0 && now.Sub(h.unavailableAt) < time.Second {
		return Sample{}, errors.New("complete host observation unavailable")
	}
	current, err := h.counters(now)
	if err != nil {
		h.unavailableAt = now
		h.cached = Sample{}
		h.previous = nil
		return Sample{}, errors.New("complete host observation unavailable")
	}
	h.unavailableAt = time.Time{}
	previous := h.previous
	h.previous = &current
	if previous == nil {
		return Sample{}, errors.New("host observation warming up")
	}
	elapsed := now.Sub(previous.at).Seconds()
	if elapsed < 1 || elapsed > 5 || current.network < previous.network {
		return Sample{}, errors.New("host observation interval invalid")
	}
	var total uint64
	for i := range current.cpu {
		if current.cpu[i] < previous.cpu[i] {
			return Sample{}, errors.New("host counters reset")
		}
		delta := current.cpu[i] - previous.cpu[i]
		if total > ^uint64(0)-delta {
			return Sample{}, errors.New("host counters overflow")
		}
		total += delta
	}
	if total == 0 {
		return Sample{}, errors.New("host cpu observation unavailable")
	}
	idle := current.cpu[3] - previous.cpu[3]
	// Conservative: IO wait counts as unavailable CPU headroom; PSI gates IO too.
	sample := Sample{At: now, CPU: 100 * (1 - float64(idle)/float64(total)), Memory: current.memory, IOPressure: current.pressure, NetworkBytesPerSecond: float64(current.network-previous.network) / elapsed, Valid: true}
	if ctx.Err() != nil || h.now().Sub(now) > time.Second {
		return Sample{}, errors.New("host sampling delayed")
	}
	h.cached = sample
	return sample, nil
}
func (h *hostSampler) counters(now time.Time) (hostCounters, error) {
	c := hostCounters{at: now}
	stat, err := h.read("/proc/stat")
	if err != nil {
		return c, err
	}
	lines := strings.SplitN(string(stat), "\n", 2)
	fields := strings.Fields(lines[0])
	if len(fields) < 9 || fields[0] != "cpu" {
		return c, errors.New("invalid cpu counters")
	}
	for i := range c.cpu {
		c.cpu[i], err = strconv.ParseUint(fields[i+1], 10, 64)
		if err != nil {
			return c, err
		}
	}
	memory, err := h.read("/proc/meminfo")
	if err != nil {
		return c, err
	}
	var total, available uint64
	seen := map[string]bool{}
	for _, line := range strings.Split(string(memory), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "MemTotal:" && f[0] != "MemAvailable:" {
			continue
		}
		if len(f) != 3 || f[2] != "kB" || seen[f[0]] {
			return c, errors.New("invalid memory counters")
		}
		seen[f[0]] = true
		v, e := strconv.ParseUint(f[1], 10, 64)
		if e != nil {
			return c, e
		}
		if f[0] == "MemTotal:" {
			total = v
		} else {
			available = v
		}
	}
	if !seen["MemAvailable:"] || total == 0 || available > total {
		return c, errors.New("memory headroom unavailable")
	}
	c.memory = 100 * (1 - float64(available)/float64(total))
	pressure, err := h.read("/proc/pressure/io")
	if err != nil {
		return c, err
	}
	found := false
	for _, line := range strings.Split(string(pressure), "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "some" {
			continue
		}
		if found || len(f) != 5 {
			return c, errors.New("invalid io pressure")
		}
		found = true
		raw, ok := strings.CutPrefix(f[1], "avg10=")
		if !ok {
			return c, errors.New("invalid io pressure")
		}
		c.pressure, err = strconv.ParseFloat(raw, 64)
		if err != nil || !(c.pressure >= 0 && c.pressure <= 100) {
			return c, errors.New("invalid io pressure")
		}
	}
	if !found {
		return c, errors.New("io pressure unavailable")
	}
	network, err := h.read("/proc/net/dev")
	if err != nil {
		return c, err
	}
	interfaces := 0
	names := map[string]bool{}
	for _, line := range strings.Split(string(network), "\n") {
		name, values, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "lo" {
			continue
		}
		if name == "" || len(name) > 64 || names[name] {
			return c, errors.New("invalid network counters")
		}
		names[name] = true
		f := strings.Fields(values)
		if len(f) != 16 {
			return c, errors.New("invalid network counters")
		}
		rx, e := strconv.ParseUint(f[0], 10, 64)
		if e != nil {
			return c, e
		}
		tx, e := strconv.ParseUint(f[8], 10, 64)
		if e != nil || rx > ^uint64(0)-tx || c.network > ^uint64(0)-(rx+tx) {
			return c, errors.New("network counters overflow")
		}
		c.network += rx + tx
		interfaces++
	}
	if interfaces == 0 {
		return c, errors.New("network headroom unavailable")
	}
	return c, nil
}
