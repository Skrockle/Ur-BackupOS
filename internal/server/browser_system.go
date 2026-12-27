package server

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"ur-backupos/internal/hostmetrics"
	"ur-backupos/internal/updates"
)

// HostMetricsSource points the console at the local node_exporter. TLS with a
// pinned CA and a client certificate is mandatory, also on loopback; there is
// no plain-HTTP fallback.
type HostMetricsSource struct {
	URL            string `json:"url"`
	CAFile         string `json:"ca_file"`
	ClientCertFile string `json:"client_cert_file"`
	ClientKeyFile  string `json:"client_key_file"`
}

// newHostMetricsSampler validates the source and builds a sampler. The URL must
// be https with an explicit IP literal and port so no name resolution or
// redirect can send the client identity elsewhere.
func newHostMetricsSampler(cfg *HostMetricsSource) (*hostmetrics.Sampler, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/metrics") {
		return nil, errors.New("host metrics source must be an https URL for /metrics")
	}
	addr, err := netip.ParseAddrPort(u.Host)
	if err != nil || addr.Port() == 0 {
		return nil, errors.New("host metrics source requires an explicit IP address and port")
	}
	for _, path := range []string{cfg.CAFile, cfg.ClientCertFile, cfg.ClientKeyFile} {
		if !filepath.IsAbs(path) {
			return nil, errors.New("host metrics trust paths must be absolute")
		}
	}
	caPEM, err := updates.ReadLocal(cfg.CAFile, 64<<10, false)
	if err != nil {
		return nil, errors.New("invalid host metrics CA file")
	}
	certPEM, err := updates.ReadLocal(cfg.ClientCertFile, 64<<10, false)
	if err != nil {
		return nil, errors.New("invalid host metrics client certificate file")
	}
	keyPEM, err := updates.ReadLocal(cfg.ClientKeyFile, 64<<10, true)
	if err != nil {
		return nil, errors.New("invalid host metrics client key file")
	}
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		return nil, errors.New("invalid host metrics client key pair")
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		return nil, errors.New("invalid host metrics CA")
	}
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: roots, Certificates: []tls.Certificate{cert}, ServerName: addr.Addr().String()},
			Proxy:               nil,
			MaxIdleConns:        1,
			IdleConnTimeout:     time.Minute,
			DisableCompression:  true,
			TLSHandshakeTimeout: 3 * time.Second,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	u.Path = "/metrics"
	return hostmetrics.NewSampler(u.String(), client), nil
}

type browserBar struct{ X, Y, H int }

type browserChart struct {
	Key, Label, Latest, Max string
	Bars                    []browserBar
}

type browserSystemView struct {
	Configured, Stale, HasData        bool
	Observed                          string
	CPU, IOWait, Load                 string
	Memory, Swap, Root, Warmest       string
	DiskRead, DiskWrite, NetRx, NetTx string
	Uptime                            string
	MemShort, RootShort               string
	Charts                            []browserChart
}

func (v browserView) Decimal(f float64, digits int) string {
	s := strconv.FormatFloat(f, 'f', digits, 64)
	if v.Language == "de" {
		s = strings.Replace(s, ".", ",", 1)
	}
	return s
}

func (v browserView) unknown() string { return v.Text("Nicht verfügbar") }

func (v browserView) percent(p *float64) string {
	if p == nil {
		return v.unknown()
	}
	return v.Decimal(*p, 1) + " %"
}

func (v browserView) bytesPerSecond(p *float64) string {
	if p == nil {
		return v.unknown()
	}
	return v.size(*p) + "/s"
}

func (v browserView) size(b float64) string {
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for b >= 1000 && i < len(units)-1 {
		b /= 1000
		i++
	}
	digits := 1
	if i == 0 {
		digits = 0
	}
	return v.Decimal(b, digits) + " " + units[i]
}

func (v browserView) usage(total, free *float64) (string, int) {
	if total == nil || free == nil || *total <= 0 || *free > *total {
		return v.unknown(), 0
	}
	used := *total - *free
	return v.size(used) + " " + v.Text("von") + " " + v.size(*total), int(used / *total * 100)
}

func buildChart(points []hostmetrics.Point, pick func(hostmetrics.Point) *float64, fixedMax float64) (bars []browserBar, max float64, latest *float64) {
	max = fixedMax
	if max == 0 {
		for _, p := range points {
			if x := pick(p); x != nil && *x > max {
				max = *x
			}
		}
		if max == 0 {
			max = 1
		}
	}
	offset := hostmetrics.Capacity - len(points)
	for i, p := range points {
		x := pick(p)
		if x == nil {
			continue
		}
		latest = x
		h := int(*x / max * 120)
		if h < 1 && *x > 0 {
			h = 1
		}
		if h > 120 {
			h = 120
		}
		bars = append(bars, browserBar{X: (offset + i) * 5, Y: 120 - h, H: h})
	}
	return bars, max, latest
}

func (b *browserUI) systemPage(w http.ResponseWriter, r *http.Request, v browserView, fail func(int, string)) {
	if !v.CanManage {
		fail(http.StatusForbidden, "Systemleistung benötigt Administratorrechte.")
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		fail(http.StatusMethodNotAllowed, "Diese Methode ist nicht verfügbar.")
		return
	}
	if r.URL.RawQuery != "" {
		fail(http.StatusBadRequest, "Ungültiger Verwaltungsaufruf.")
		return
	}
	v.Title = "Systemleistung"
	v.Section = "system"
	s := &browserSystemView{}
	v.System = s
	sampler := b.hostMetrics.Load()
	if sampler == nil {
		v.Notice = "Keine lokale Systemmessung konfiguriert."
		b.render(w, http.StatusOK, v)
		return
	}
	s.Configured = true
	view := sampler.View()
	if view.Latest == nil {
		v.Error = "Systemmessung nicht verfügbar. Seite später erneut öffnen."
		b.render(w, http.StatusServiceUnavailable, v)
		return
	}
	s.HasData, s.Stale = true, view.Stale
	s.Observed = v.Date(view.LastSuccess)
	if view.Stale {
		v.Notice = "Systemmessung ist veraltet. Angezeigt wird der letzte erfolgreiche Stand."
	}
	l := view.Latest
	if l.Load1 != nil && l.Load5 != nil && l.Load15 != nil {
		s.Load = v.Decimal(*l.Load1, 2) + " / " + v.Decimal(*l.Load5, 2) + " / " + v.Decimal(*l.Load15, 2)
	} else {
		s.Load = v.unknown()
	}
	s.Warmest = b.warmestDisk(v, time.Now())
	var memPct, rootPct int
	s.Memory, memPct = v.usage(l.MemTotal, l.MemAvailable)
	s.Swap, _ = v.usage(l.SwapTotal, l.SwapFree)
	s.Root, rootPct = v.usage(l.RootSize, l.RootAvail)
	s.MemShort, s.RootShort = v.Number(memPct)+" %", v.Number(rootPct)+" %"
	if s.Memory == v.unknown() {
		s.MemShort = v.unknown()
	}
	if s.Root == v.unknown() {
		s.RootShort = v.unknown()
	}
	s.Uptime = v.unknown()
	if l.BootTime != nil && *l.BootTime > 0 {
		d := l.At.Sub(time.Unix(int64(*l.BootTime), 0))
		if d > 0 {
			days := int(d.Hours()) / 24
			s.Uptime = v.Number(days) + " " + v.Text("Tage") + " " + v.Number(int(d.Hours())%24) + " " + v.Text("Std")
		}
	}
	var last hostmetrics.Point
	if n := len(view.History); n > 0 {
		last = view.History[n-1]
	}
	s.CPU, s.IOWait = v.percent(last.CPUPercent), v.percent(last.IOWaitPercent)
	s.DiskRead, s.DiskWrite = v.bytesPerSecond(last.DiskReadBps), v.bytesPerSecond(last.DiskWriteBps)
	s.NetRx, s.NetTx = v.bytesPerSecond(last.NetRxBps), v.bytesPerSecond(last.NetTxBps)
	bars, _, _ := buildChart(view.History, func(p hostmetrics.Point) *float64 { return p.CPUPercent }, 100)
	s.Charts = append(s.Charts, browserChart{Key: "cpu", Label: "Prozessorlast", Latest: s.CPU, Max: "100 %", Bars: bars})
	bars, max, _ := buildChart(view.History, func(p hostmetrics.Point) *float64 { return p.NetRxBps }, 0)
	s.Charts = append(s.Charts, browserChart{Key: "net", Label: "Netzwerk eingehend", Latest: s.NetRx, Max: v.size(max) + "/s", Bars: bars})
	b.render(w, http.StatusOK, v)
}
