// Package hostmetrics reads a bounded set of host gauges and counters from the
// kernel or a local node_exporter and keeps a short in-memory history for the web UI.
//
// It never writes to disk, never starts work on the host and treats every
// missing metric as unknown rather than zero. The history is a convenience
// view: longer retention and alerting remain with the external Prometheus.
package hostmetrics

import (
	"bytes"
	"context"
	"errors"
	"io"
	"maps"
	"math"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	dto "github.com/prometheus/client_model/go"
	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
)

const (
	// MaxBody bounds one scrape. The allowlisted collectors produce far less.
	MaxBody = 4 << 20
	// Interval is the scrape period (matches the planned 30 s host scrape).
	Interval = 30 * time.Second
	// Capacity keeps 60 minutes at Interval.
	Capacity = 120
	// StaleAfter marks the latest observation as outdated.
	StaleAfter = 3 * Interval
)

// Raw is one parsed scrape. Pointers are nil when the metric was not exported.
type Raw struct {
	At                                                  time.Time
	CPUIdle, CPUTotal                                   *float64 // counters, summed over CPUs
	MemTotal, MemAvailable, SwapTotal, SwapFree         *float64
	Load1, Load5, Load15                                *float64
	NetRx, NetTx, DiskRead, DiskWrite, IOWaitingSeconds *float64 // counters
	RootSize, RootAvail, BootTime                       *float64
	// Devices are the counters of all block devices by "major:minor", only
	// read from the kernel.
	Devices map[string]DiskBytes
}

var (
	wholeDisk  = regexp.MustCompile(`^(sd[a-z]+|vd[a-z]+|xvd[a-z]+|nvme[0-9]+n[0-9]+|mmcblk[0-9]+|md[0-9]+)$`)
	virtualNIC = regexp.MustCompile(`^(lo|veth.*|docker.*|br-.*|virbr.*|tun.*|tap.*)$`)
)

func label(m *dto.Metric, name string) string {
	for _, l := range m.GetLabel() {
		if l.GetName() == name {
			return l.GetValue()
		}
	}
	return ""
}

func value(f *dto.MetricFamily, m *dto.Metric) float64 {
	switch f.GetType() {
	case dto.MetricType_COUNTER:
		return m.GetCounter().GetValue()
	case dto.MetricType_GAUGE:
		return m.GetGauge().GetValue()
	}
	return m.GetUntyped().GetValue()
}

func add(dst **float64, v float64) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return
	}
	if *dst == nil {
		x := 0.0
		*dst = &x
	}
	**dst += v
}

// Parse reads the Prometheus text exposition of one scrape.
func Parse(r io.Reader, at time.Time) (Raw, error) {
	parser := expfmt.NewTextParser(model.UTF8Validation)
	families, err := parser.TextToMetricFamilies(io.LimitReader(r, MaxBody))
	if err != nil {
		return Raw{}, errors.New("host metrics response is not valid text exposition")
	}
	raw := Raw{At: at}
	for name, f := range families {
		for _, m := range f.GetMetric() {
			v := value(f, m)
			switch name {
			case "node_cpu_seconds_total":
				add(&raw.CPUTotal, v)
				if mode := label(m, "mode"); mode == "idle" || mode == "iowait" {
					add(&raw.CPUIdle, v)
				}
			case "node_memory_MemTotal_bytes":
				add(&raw.MemTotal, v)
			case "node_memory_MemAvailable_bytes":
				add(&raw.MemAvailable, v)
			case "node_memory_SwapTotal_bytes":
				add(&raw.SwapTotal, v)
			case "node_memory_SwapFree_bytes":
				add(&raw.SwapFree, v)
			case "node_load1":
				add(&raw.Load1, v)
			case "node_load5":
				add(&raw.Load5, v)
			case "node_load15":
				add(&raw.Load15, v)
			case "node_network_receive_bytes_total":
				if !virtualNIC.MatchString(label(m, "device")) {
					add(&raw.NetRx, v)
				}
			case "node_network_transmit_bytes_total":
				if !virtualNIC.MatchString(label(m, "device")) {
					add(&raw.NetTx, v)
				}
			case "node_disk_read_bytes_total":
				if wholeDisk.MatchString(label(m, "device")) {
					add(&raw.DiskRead, v)
				}
			case "node_disk_written_bytes_total":
				if wholeDisk.MatchString(label(m, "device")) {
					add(&raw.DiskWrite, v)
				}
			case "node_pressure_io_waiting_seconds_total":
				add(&raw.IOWaitingSeconds, v)
			case "node_filesystem_size_bytes":
				if label(m, "mountpoint") == "/" {
					add(&raw.RootSize, v)
				}
			case "node_filesystem_avail_bytes":
				if label(m, "mountpoint") == "/" {
					add(&raw.RootAvail, v)
				}
			case "node_boot_time_seconds":
				add(&raw.BootTime, v)
			}
		}
	}
	if raw.CPUTotal == nil && raw.MemTotal == nil && raw.Load1 == nil {
		return Raw{}, errors.New("host metrics response has no recognised host metrics")
	}
	return raw, nil
}

// Point is one derived history sample. Rates need two scrapes and are nil
// after a counter reset or when the source metric is missing.
type Point struct {
	At                                            time.Time
	CPUPercent, IOWaitPercent                     *float64
	NetRxBps, NetTxBps, DiskReadBps, DiskWriteBps *float64
	MemUsedPercent                                *float64
}

func rate(prev, cur *float64, seconds float64) *float64 {
	if prev == nil || cur == nil || seconds <= 0 || *cur < *prev {
		return nil
	}
	v := (*cur - *prev) / seconds
	return &v
}

func derive(prev, cur Raw) Point {
	p := Point{At: cur.At}
	seconds := cur.At.Sub(prev.At).Seconds()
	if prev.CPUTotal != nil && cur.CPUTotal != nil && prev.CPUIdle != nil && cur.CPUIdle != nil {
		total, idle := *cur.CPUTotal-*prev.CPUTotal, *cur.CPUIdle-*prev.CPUIdle
		if total > 0 && idle >= 0 && idle <= total {
			v := (1 - idle/total) * 100
			p.CPUPercent = &v
		}
	}
	if w := rate(prev.IOWaitingSeconds, cur.IOWaitingSeconds, seconds); w != nil {
		v := math.Min(*w*100, 100)
		p.IOWaitPercent = &v
	}
	p.NetRxBps = rate(prev.NetRx, cur.NetRx, seconds)
	p.NetTxBps = rate(prev.NetTx, cur.NetTx, seconds)
	p.DiskReadBps = rate(prev.DiskRead, cur.DiskRead, seconds)
	p.DiskWriteBps = rate(prev.DiskWrite, cur.DiskWrite, seconds)
	if cur.MemTotal != nil && cur.MemAvailable != nil && *cur.MemTotal > 0 {
		v := (1 - *cur.MemAvailable / *cur.MemTotal) * 100
		p.MemUsedPercent = &v
	}
	return p
}

// View is an immutable copy for rendering.
type View struct {
	Configured, Stale bool
	LastSuccess       time.Time
	Latest            *Raw
	History           []Point // oldest first, at most Capacity
	// Devices are the last rates per block device ("major:minor").
	Devices map[string]DiskBytes
}

// Sampler scrapes periodically; all state lives in memory.
type Sampler struct {
	read func(context.Context) (Raw, error)
	now  func() time.Time

	mu      sync.Mutex
	history []Point
	prev    *Raw
	latest  *Raw
	devices map[string]DiskBytes
	lastOK  time.Time
	healthy bool
}

// NewSampler returns a sampler for url using client. The caller owns transport
// security: the server only builds an mTLS client against pinned roots.
func NewSampler(url string, client *http.Client) *Sampler {
	return NewSamplerWithClock(url, client, time.Now)
}

// NewSamplerWithClock is NewSampler with an injectable clock for deterministic tests.
func NewSamplerWithClock(url string, client *http.Client, now func() time.Time) *Sampler {
	return &Sampler{read: overHTTP(url, client, now), now: now}
}

func scrape(ctx context.Context, url string, client *http.Client, now func() time.Time) (Raw, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return Raw{}, err
	}
	res, err := client.Do(req)
	if err != nil {
		return Raw{}, errors.New("host metrics source unreachable")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Raw{}, errors.New("host metrics source returned an error status")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, MaxBody+1))
	if err != nil || len(body) > MaxBody {
		return Raw{}, errors.New("host metrics response unreadable or too large")
	}
	return Parse(bytes.NewReader(body), now())
}

// Poll performs one scrape and records it.
func (s *Sampler) Poll(ctx context.Context) error {
	raw, err := s.read(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.healthy = false
		return err
	}
	if s.prev != nil {
		s.history = append(s.history, derive(*s.prev, raw))
		s.devices = deviceRates(*s.prev, raw)
		if len(s.history) > Capacity {
			s.history = append([]Point(nil), s.history[len(s.history)-Capacity:]...)
		}
	}
	r := raw
	s.prev, s.latest, s.lastOK, s.healthy = &r, &r, raw.At, true
	return nil
}

// Run scrapes until ctx ends. Failures only mark the view unavailable.
func (s *Sampler) Run(ctx context.Context) {
	_ = s.Poll(ctx)
	ticker := time.NewTicker(Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			_ = s.Poll(ctx)
		}
	}
}

// View returns a copy of the current state.
func (s *Sampler) View() View {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := View{Configured: true, LastSuccess: s.lastOK, History: append([]Point(nil), s.history...)}
	if s.latest != nil {
		l := *s.latest
		v.Latest = &l
	}
	v.Devices = maps.Clone(s.devices)
	v.Stale = !s.healthy || s.latest == nil || s.now().Sub(s.lastOK) > StaleAfter
	return v
}

// Names lists the node_exporter families the parser reads (for documentation and tests).
func Names() []string {
	return strings.Fields("node_cpu_seconds_total node_memory_MemTotal_bytes node_memory_MemAvailable_bytes node_memory_SwapTotal_bytes node_memory_SwapFree_bytes node_load1 node_load5 node_load15 node_network_receive_bytes_total node_network_transmit_bytes_total node_disk_read_bytes_total node_disk_written_bytes_total node_pressure_io_waiting_seconds_total node_filesystem_size_bytes node_filesystem_avail_bytes node_boot_time_seconds")
}
