package server

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"ur-backupos/internal/buildinfo"
	"ur-backupos/internal/journalview"
	"ur-backupos/internal/state"
)

const (
	diagnosticsFormat   = 1
	diagnosticsHours    = 168
	diagnosticsMessages = 500
	diagnosticsFailures = 50
)

// diagnostics is everything a package can hold: a fixed list of fields. The
// only free text are the messages of the journal, and those go through a
// diagnosticsFilter. Names of computers, accounts, disks and files, addresses
// and keys have no field.
type diagnostics struct {
	Format       int                      `json:"format"`
	Created      time.Time                `json:"created"`
	Build        buildinfo.Info           `json:"build"`
	Version      uint64                   `json:"version,omitempty"`
	Schema       int                      `json:"state_schema"`
	System       *diagnosticsSystem       `json:"system,omitempty"`
	Services     []diagnosticsService     `json:"services"`
	Pool         *diagnosticsPool         `json:"pool,omitempty"`
	Disks        []diagnosticsDisk        `json:"disks,omitempty"`
	Jobs         map[string]int           `json:"jobs"` // kind/state
	Failures     []diagnosticsFailure     `json:"failures"`
	Certificates []diagnosticsCertificate `json:"certificates"`
	Journal      []journalview.Entry      `json:"journal"`
	// JournalMore: older messages of the time range did not fit.
	JournalMore  bool `json:"journal_more,omitempty"`
	JournalError bool `json:"journal_error,omitempty"`
}

type diagnosticsSystem struct {
	Booted      time.Time `json:"booted,omitzero"`
	Load5       *float64  `json:"load_5,omitempty"`
	MemoryTotal *float64  `json:"memory_total,omitempty"`
	MemoryFree  *float64  `json:"memory_available,omitempty"`
	RootTotal   *float64  `json:"root_total,omitempty"`
	RootFree    *float64  `json:"root_available,omitempty"`
}

type diagnosticsService struct {
	Unit     string    `json:"unit"`
	Active   string    `json:"active"`
	Sub      string    `json:"sub"`
	Result   string    `json:"result"`
	Since    time.Time `json:"since,omitzero"`
	Restarts int       `json:"restarts"`
}

type diagnosticsPool struct {
	State   string            `json:"state"`
	Mounted int               `json:"mounted"`
	Missing int               `json:"missing"`
	Slots   []diagnosticsSlot `json:"slots"`
}

type diagnosticsSlot struct {
	Slot string `json:"slot"`
	Size uint64 `json:"size,omitempty"`
	Used uint64 `json:"used,omitempty"`
}

// diagnosticsDisk has no model and no serial number. Place is the slot in the
// pool or "system".
type diagnosticsDisk struct {
	Place       string  `json:"place,omitempty"`
	Verdict     string  `json:"verdict"`
	Temperature *int    `json:"temperature,omitempty"`
	Hours       *uint64 `json:"hours,omitempty"`
	Replaced    *uint64 `json:"replaced,omitempty"`
	Unreadable  *uint64 `json:"unreadable,omitempty"`
	Worn        *int    `json:"worn,omitempty"`
}

type diagnosticsFailure struct {
	Finished time.Time `json:"finished,omitzero"`
	Kind     string    `json:"kind"`
	State    string    `json:"state"`
	Stage    string    `json:"stage,omitempty"`
	Class    string    `json:"class,omitempty"`
}

type diagnosticsCertificate struct {
	Name  string    `json:"name"`
	Until time.Time `json:"valid_until,omitzero"`
}

// diagnosticsFilter removes what could name a person, a computer or a file
// from a message. It rather takes too much: a path ends at the next mark or
// at the end of the message, since names of files may contain blanks.
type diagnosticsFilter struct{ names []*regexp.Regexp }

var diagnosticsRules = []struct {
	match *regexp.Regexp
	put   string
}{
	{regexp.MustCompile(`(?i)-----BEGIN.*`), "<secret>"},
	{regexp.MustCompile(`(?i)AGE-SECRET-KEY-\S*`), "<secret>"},
	{regexp.MustCompile(`(?i)\b(pass\w*|secret\w*|token\w*|\w*key|authorization|cookie|credential\w*)(\s*[=:]\s*|\s+is\s+)("[^"]*"|\S+)(\s+\S{16,})?`), "$1$2<secret>"},
	{regexp.MustCompile(`"[^"]*"|“[^”]*”|„[^“”]*[“”]|«[^»]*»|'[^']*'` + "|`[^`]*`"), "<text>"},
	{regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://\S+`), "<address>"},
	{regexp.MustCompile(`(?i)\b[0-9a-f]{2}(:[0-9a-f]{2}){5}\b`), "<address>"},
	{regexp.MustCompile(`\b\d{1,3}(\.\d{1,3}){3}(:\d+|/\d+)?\b`), "<address>"},
	{regexp.MustCompile(`(?i)\[?\b[0-9a-f]{0,4}(:[0-9a-f]{0,4}){2,7}\b\]?`), "<address>"},
	{regexp.MustCompile(`(?i)([a-z]:\\|\\\\|~/|\.{0,2}/)([^:;,()<>]|<[a-z]+>)*`), "<path>"},
	{regexp.MustCompile(`\S*[/\\]\S*`), "<path>"},
	{regexp.MustCompile(`\S+@\S+\.\S+`), "<address>"},
	{regexp.MustCompile(`[A-Za-z0-9+_=-]{20,}`), "<value>"},
}

var (
	diagnosticsFile = regexp.MustCompile(`[^\s<>]*\.[A-Za-z][A-Za-z0-9]{0,7}\b`)
	diagnosticsUnit = regexp.MustCompile(`^(urbackupos-[a-z0-9@-]+|rustfs|chronyd|NetworkManager|nftables|systemd-[a-z-]+)\.(service|socket|path|target|timer)$`)
	diagnosticsWord = regexp.MustCompile(`\S+`)
)

func newDiagnosticsFilter(names []string) diagnosticsFilter {
	var f diagnosticsFilter
	names = slices.Clone(names)
	slices.SortFunc(names, func(a, b string) int { return len(b) - len(a) })
	for _, name := range slices.Compact(names) {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		pattern := `(?i)(^|[^\pL\pN])` + regexp.QuoteMeta(name) + `($|[^\pL\pN])`
		if len(name) >= 4 { // also as part of a longer name, for example a bucket
			pattern = `(?i)()\S*` + regexp.QuoteMeta(name) + `\S*()`
		}
		f.names = append(f.names, regexp.MustCompile(pattern))
	}
	return f
}

func (f diagnosticsFilter) clean(s string) string {
	// Our own units are safe and useful; they pass as they are.
	units := map[string]bool{}
	for _, word := range diagnosticsWord.FindAllString(s, -1) {
		if word = strings.TrimRight(word, ".:,;"); diagnosticsUnit.MatchString(word) {
			units[word] = true
		}
	}
	keep := []string{}
	for unit := range units {
		keep = append(keep, unit)
	}
	slices.SortFunc(keep, func(a, b string) int { return len(b) - len(a) })
	for i, unit := range keep {
		s = strings.ReplaceAll(s, unit, "\x00"+string(rune('A'+i%26))+"\x00")
	}
	for _, rule := range diagnosticsRules {
		s = rule.match.ReplaceAllString(s, rule.put)
	}
	for _, name := range f.names {
		// Neighbours share a border, so once is not enough.
		s = name.ReplaceAllString(name.ReplaceAllString(s, "$1<name>$2"), "$1<name>$2")
	}
	s = diagnosticsFile.ReplaceAllString(s, "<file>")
	for i, unit := range keep {
		s = strings.ReplaceAll(s, "\x00"+string(rune('A'+i%26))+"\x00", unit)
	}
	return s
}

// collectDiagnostics gathers what can be read now. A part that cannot be read
// is missing; the package is for appliances with a problem.
func (b *browserUI) collectDiagnostics(ctx context.Context, c state.VaultCaller, now time.Time) ([]byte, diagnostics, error) {
	d := diagnostics{Format: diagnosticsFormat, Created: now.Truncate(time.Second), Build: buildinfo.Current("urbackupos-server"), Schema: state.SchemaVersion, Services: []diagnosticsService{}, Jobs: map[string]int{}, Failures: []diagnosticsFailure{}, Certificates: []diagnosticsCertificate{}, Journal: []journalview.Entry{}}
	snapshot, err := b.store.Snapshot(ctx)
	if err != nil {
		return nil, d, err
	}
	names := []string{}
	if host, err := os.Hostname(); err == nil {
		names = append(names, host, strings.SplitN(host, ".", 2)[0])
	}
	for _, s := range snapshot.Sources {
		names = append(names, s.ID)
	}
	for _, s := range snapshot.Targets {
		names = append(names, s.ID)
	}
	for _, s := range snapshot.Policies {
		names = append(names, s.ID)
	}
	identities, err := b.store.ListIdentities(ctx, c)
	if err != nil {
		return nil, d, err
	}
	for _, i := range identities {
		names = append(names, i.ID)
	}
	if b.accounts {
		accounts, err := b.store.ConsoleAccounts(ctx, c, now)
		if err != nil {
			return nil, d, err
		}
		for _, a := range accounts {
			names = append(names, a.ID)
		}
	}
	for _, j := range slices.Backward(snapshot.Jobs) {
		d.Jobs[j.Kind+"/"+j.State]++
		if j.FailureClass == "" && j.FailureStage == "" || len(d.Failures) == diagnosticsFailures {
			continue
		}
		f := diagnosticsFailure{Kind: j.Kind, State: j.State, Stage: j.FailureStage, Class: j.FailureClass}
		if j.FinishedAt > 0 {
			f.Finished = time.Unix(j.FinishedAt, 0).UTC()
		}
		d.Failures = append(d.Failures, f)
	}
	if b.updates != nil {
		d.Version = uint64(b.updates.system.Version)
	}
	if sampler := b.hostMetrics.Load(); sampler != nil {
		if raw := sampler.View().Latest; raw != nil {
			d.System = &diagnosticsSystem{Load5: raw.Load5, MemoryTotal: raw.MemTotal, MemoryFree: raw.MemAvailable, RootTotal: raw.RootSize, RootFree: raw.RootAvail}
			if raw.BootTime != nil {
				d.System.Booted = time.Unix(int64(*raw.BootTime), 0).UTC()
			}
		}
	}
	if b.services != nil {
		if states, err := b.services(ctx); err == nil {
			for _, s := range serviceUnits {
				is := states[s.unit]
				d.Services = append(d.Services, diagnosticsService{s.unit, is.active, is.sub, is.result, is.since, is.restarts})
			}
		}
	}
	if b.poolHealth != nil {
		health, uses, _ := b.poolHealth.measured(ctx)
		d.Pool = &diagnosticsPool{State: string(health.State), Mounted: health.Mounted, Missing: len(health.Missing), Slots: []diagnosticsSlot{}}
		for _, m := range health.Members {
			d.Pool.Slots = append(d.Pool.Slots, diagnosticsSlot{m.Slot, uses[m.Slot].size, uses[m.Slot].used})
		}
	}
	disks, _, _ := b.disks(d.Created)
	for _, s := range disks {
		d.Disks = append(d.Disks, diagnosticsDisk{s.place, string(s.Verdict()), s.Temperature, s.Hours, s.Replaced, s.Unreadable, s.Worn})
	}
	if b.certificates != nil {
		for _, e := range b.certificates.list {
			entry := diagnosticsCertificate{Name: e.key}
			if cert, err := e.read(); err == nil {
				entry.Until = cert.NotAfter.UTC()
			}
			d.Certificates = append(d.Certificates, entry)
		}
	}
	filter := newDiagnosticsFilter(names)
	d.JournalError = b.journal == nil
	for request := (journalview.Request{Service: journalview.All, Level: 4, Hours: diagnosticsHours}); b.journal != nil; {
		page, err := b.journal(ctx, request)
		if err != nil {
			d.JournalError = true
			break
		}
		for _, e := range page.Entries {
			d.Journal = append(d.Journal, journalview.Entry{At: e.At.UTC(), Level: e.Level, Source: filter.clean(e.Source), Message: filter.clean(e.Message)})
		}
		if request.Before = page.Next; page.Next == "" || len(d.Journal) >= diagnosticsMessages {
			d.JournalMore = page.Next != ""
			break
		}
	}
	var out strings.Builder
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err = encoder.Encode(d); err != nil {
		return nil, d, err
	}
	return []byte(out.String()), d, nil
}
