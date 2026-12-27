package hostmetrics

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Local reads the same values straight from the kernel, without another
// program. It only opens a fixed set of world-readable files.
type Local struct {
	Proc string // normally /proc
	// Root is what is occupied on the system partition.
	Root func() (used, size uint64, err error)
}

// NewLocalSampler returns a sampler that reads this host.
func NewLocalSampler(l Local, now func() time.Time) *Sampler {
	return &Sampler{read: func(context.Context) (Raw, error) { return l.read(now()) }, now: now}
}

const (
	sectorBytes = 512 // unit of /proc/diskstats on every disk
	userHZ      = 100 // unit of /proc/stat
)

func (l Local) lines(name string) [][]string {
	f, err := os.Open(filepath.Join(l.Proc, name))
	if err != nil {
		return nil
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1<<20))
	if err != nil {
		return nil
	}
	var out [][]string
	for _, line := range strings.Split(string(data), "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			out = append(out, fields)
		}
	}
	return out
}

// number adds the value in units; what is not a number stays unknown.
func number(dst **float64, s string, unit float64) {
	if v, err := strconv.ParseFloat(s, 64); err == nil {
		add(dst, v*unit)
	}
}

func (l Local) read(at time.Time) (Raw, error) {
	raw := Raw{At: at, Devices: map[string]DiskBytes{}}
	var ioWait *float64
	cpus := 0
	for _, f := range l.lines("stat") {
		switch {
		case f[0] == "cpu" && len(f) >= 9:
			// user nice system idle iowait irq softirq steal; guest time is
			// already part of user.
			for i, s := range f[1:9] {
				number(&raw.CPUTotal, s, 1.0/userHZ)
				if i == 3 || i == 4 {
					number(&raw.CPUIdle, s, 1.0/userHZ)
				}
			}
			number(&ioWait, f[5], 1.0/userHZ)
		case strings.HasPrefix(f[0], "cpu"):
			cpus++
		case f[0] == "btime" && len(f) == 2:
			number(&raw.BootTime, f[1], 1)
		}
	}
	memory := map[string]**float64{"MemTotal:": &raw.MemTotal, "MemAvailable:": &raw.MemAvailable, "SwapTotal:": &raw.SwapTotal, "SwapFree:": &raw.SwapFree}
	for _, f := range l.lines("meminfo") {
		if dst := memory[f[0]]; dst != nil && len(f) == 3 && f[2] == "kB" {
			number(dst, f[1], 1024)
		}
	}
	for _, f := range l.lines("loadavg") {
		if len(f) >= 3 {
			number(&raw.Load1, f[0], 1)
			number(&raw.Load5, f[1], 1)
			number(&raw.Load15, f[2], 1)
		}
	}
	for _, f := range l.lines("net/dev") {
		// "eth0:" may be followed by its first number without a space.
		name, rest, ok := strings.Cut(strings.Join(f, " "), ":")
		if values := strings.Fields(rest); ok && len(values) >= 9 && !virtualNIC.MatchString(name) {
			number(&raw.NetRx, values[0], 1)
			number(&raw.NetTx, values[8], 1)
		}
	}
	for _, f := range l.lines("diskstats") {
		if len(f) < 10 {
			continue
		}
		var read, written *float64
		number(&read, f[5], sectorBytes)
		number(&written, f[9], sectorBytes)
		if read == nil || written == nil {
			continue
		}
		raw.Devices[f[0]+":"+f[1]] = DiskBytes{*read, *written}
		if wholeDisk.MatchString(f[2]) {
			add(&raw.DiskRead, *read)
			add(&raw.DiskWrite, *written)
		}
	}
	for _, f := range l.lines("pressure/io") {
		if total, ok := strings.CutPrefix(f[len(f)-1], "total="); ok && f[0] == "some" {
			number(&raw.IOWaitingSeconds, total, 1e-6)
		}
	}
	// Rocky's kernel starts without pressure accounting; the share of
	// processor time spent waiting for disks says the same more coarsely.
	if raw.IOWaitingSeconds == nil && ioWait != nil && cpus > 0 {
		add(&raw.IOWaitingSeconds, *ioWait/float64(cpus))
	}
	if l.Root != nil {
		if used, size, err := l.Root(); err == nil && size > 0 && used <= size {
			add(&raw.RootSize, float64(size))
			add(&raw.RootAvail, float64(size-used))
		}
	}
	if raw.CPUTotal == nil && raw.MemTotal == nil && raw.Load1 == nil {
		return Raw{}, errors.New("host metrics unreadable")
	}
	return raw, nil
}

// DiskBytes are the counters or, in a View, the bytes per second of one block
// device.
type DiskBytes struct{ Read, Written float64 }

func deviceRates(prev, cur Raw) map[string]DiskBytes {
	seconds, out := cur.At.Sub(prev.At).Seconds(), map[string]DiskBytes{}
	for id, c := range cur.Devices {
		p, ok := prev.Devices[id]
		if !ok {
			continue
		}
		read, written := rate(&p.Read, &c.Read, seconds), rate(&p.Written, &c.Written, seconds)
		if read != nil && written != nil {
			out[id] = DiskBytes{*read, *written}
		}
	}
	return out
}

func overHTTP(url string, client *http.Client, now func() time.Time) func(context.Context) (Raw, error) {
	return func(ctx context.Context) (Raw, error) { return scrape(ctx, url, client, now) }
}
