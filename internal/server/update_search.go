package server

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"
	"ur-backupos/internal/updatesource"
)

const (
	searchSettingsFile = "settings.json"
	searchStateFile    = "found.json"
	searchDownloadFile = "download.part"
	searchFormat       = 1
	// searchActor stands in the audit ledger for what nobody clicked.
	searchActor  = "update-search"
	searchLook   = time.Minute
	searchPause  = 24 * time.Hour
	searchSpread = 4 * time.Hour
	// A failed attempt is repeated on its own, later each time.
	searchRetry    = 15 * time.Minute
	searchRetryMax = 24 * time.Hour
	searchTimeout  = 2 * time.Minute
	partAttempts   = 3
)

// searchSettings is what administrators choose. The zero value of the switches
// is on, so an appliance without the file searches at the published address.
type searchSettings struct {
	Format int `json:"format"`
	updatesource.Source
	NoSearch   bool `json:"no_search,omitempty"`
	NoDownload bool `json:"no_download,omitempty"`
}

// searchState survives a restart: what was found and how much of it is here.
type searchState struct {
	Format int       `json:"format"`
	Source string    `json:"source"` // the offer belongs to this address
	At     time.Time `json:"at"`     // last search that was answered
	Next   time.Time `json:"next"`
	Reason string    `json:"reason,omitempty"`
	// Attempts in a row that failed, for a search and for the download.
	Failed int `json:"failed,omitempty"`
	Broken int `json:"broken,omitempty"`

	Tag  string              `json:"tag,omitempty"`
	List *sysupdate.PartList `json:"list,omitempty"` // newer than the installed version
	Done int                 `json:"done,omitempty"` // complete parts in the download file
	// Handed is the version that the helper got; it is not fetched twice.
	Handed int64 `json:"handed,omitempty"`
	// Paused is the version whose transfer somebody stopped; only a click goes on.
	Paused int64 `json:"paused,omitempty"`
	// Whole names the installed version whose files no small package fits.
	Whole string `json:"whole,omitempty"`
}

// updateSearch looks for versions and fetches them for the same check that an
// uploaded file goes through. One worker does both, one after the other.
type updateSearch struct {
	dir  string // settings and state
	h    *updateHandoff
	hand func(context.Context) error // asks the helper to check the package
	idle func() bool                 // no other update step is going on
	have func() int64                // version of the package that is ready here
	// misfit is the version whose small package does not fit this system.
	misfit func() int64
	// next carries a development build one step on; true if it asked for one.
	next func(context.Context) (bool, error)
	now  func() time.Time

	wake chan bool // true: somebody asked for the download as well

	mu      sync.Mutex // both files
	asked   string     // like running, but the worker has not begun yet
	running string     // "", "search" or "download"
	auto    bool       // the download began without a click on it
	got     int64      // bytes of the part being fetched
	stop    context.CancelFunc
}

func newUpdateSearch(dir string, h *updateHandoff) (*updateSearch, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return nil, errors.New("invalid update search directory")
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, errors.New("invalid update search directory")
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("invalid update search directory")
	}
	return &updateSearch{dir: dir, h: h, now: func() time.Time { return time.Now().UTC() }, wake: make(chan bool, 1)}, nil
}

func (s *updateSearch) settings() searchSettings {
	set := searchSettings{}
	data, err := spool.Read(filepath.Join(s.dir, searchSettingsFile), 8<<10)
	if err == nil && strictjson.Decode(data, &set) == nil && set.Format == searchFormat {
		if checked, err := updatesource.Parse(set.Address, set.Insecure); err == nil {
			set.Source = checked
			return set
		}
	}
	set = searchSettings{Format: searchFormat, Source: updatesource.Source{Address: updatesource.Default}}
	if !errors.Is(err, os.ErrNotExist) {
		// Unreadable settings go nowhere on their own.
		set.NoSearch, set.NoDownload = true, true
	}
	return set
}

// state drops an offer that is no longer one: another source, a version that
// is installed by now, or a list that did not survive.
func (s *updateSearch) state() searchState {
	var st searchState
	data, err := spool.Read(filepath.Join(s.dir, searchStateFile), 128<<10)
	if err != nil || strictjson.Decode(data, &st) != nil || st.Format != searchFormat {
		return searchState{Format: searchFormat}
	}
	if st.Source != s.origin() {
		return searchState{Format: searchFormat}
	}
	if st.List != nil {
		data, err := st.List.Encode()
		if err == nil {
			_, err = sysupdate.ParsePartList(data)
		}
		if err != nil || st.Tag != sysupdate.Tag(st.List.Name) || st.Done < 0 || st.Done > len(st.List.Parts) || !s.h.follows(st.List.Version) {
			st.Tag, st.List, st.Done = "", nil, 0
		}
	}
	return st
}

func (s *updateSearch) save(st searchState) error {
	st.Format, st.Source = searchFormat, s.origin()
	return spool.Write(filepath.Join(s.dir, searchStateFile), st, 0o600)
}

// choose stores the settings; a running transfer ends with the old ones.
func (s *updateSearch) choose(set searchSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	set.Format = searchFormat
	old := s.settings()
	if err := spool.Write(filepath.Join(s.dir, searchSettingsFile), set, 0o600); err != nil {
		return err
	}
	if s.stop != nil && (old.Source != set.Source || set.NoDownload && s.running == "download") {
		s.stop()
	}
	if old.Source != set.Source {
		_ = os.Remove(s.part())
		_ = os.Remove(filepath.Join(s.dir, searchStateFile))
		if !set.NoSearch {
			s.queue(false)
		}
	}
	return nil
}

func (s *updateSearch) part() string { return filepath.Join(s.h.dir, searchDownloadFile) }

// ask starts a search now, with download only the fetch of what was found. It
// is false if other work is going on; asking twice for the same is no mistake.
func (s *updateSearch) ask(download bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if at := s.at(); at != "" {
		return !download || at == "download"
	}
	if download {
		if st := s.state(); st.Paused != 0 {
			if st.Paused = 0; s.save(st) != nil {
				return false
			}
		}
	}
	s.queue(download)
	return true
}

// queue wakes the worker; the page shows the work from this moment on.
func (s *updateSearch) queue(download bool) {
	select {
	case s.wake <- download:
		if s.asked = "search"; download {
			s.asked = "download"
		}
	default:
	}
}

// at names the work that is going on or asked for.
func (s *updateSearch) at() string {
	if s.running != "" {
		return s.running
	}
	return s.asked
}

// pause ends a search or a transfer. What is here already stays, but nothing
// fetches the rest until somebody asks for it.
func (s *updateSearch) pause() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.state(); st.List != nil && s.at() == "download" {
		st.Paused = st.List.Version
		if err := s.save(st); err != nil {
			return err
		}
	}
	if s.asked != "" {
		select {
		case <-s.wake:
		default:
		}
		s.asked = ""
	}
	if s.stop != nil {
		s.stop()
	}
	return nil
}

// take is false if the work was called off before it began.
func (s *updateSearch) take(asked bool, stop context.CancelFunc) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if asked {
		if s.asked == "" {
			return false
		}
		s.running, s.asked, s.auto, s.got = s.asked, "", false, 0
	}
	s.stop = stop
	return true
}

func (s *updateSearch) begin(what string, auto bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.running, s.auto, s.got = what, auto, 0
	if what == "" {
		s.stop = nil
	}
}

func (s *updateSearch) watch(ctx context.Context, every time.Duration, report func(string)) {
	timer := time.NewTimer(every)
	defer timer.Stop()
	last := ""
	for {
		asked, download := false, false
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case download = <-s.wake:
			asked = true
		}
		work, stop := context.WithCancel(ctx)
		if !s.take(asked, stop) {
			stop()
			continue
		}
		err := s.round(work, asked, download)
		stop()
		timer.Reset(s.pace(every))
		if message := reasonOf(err); message != last {
			if last = message; message != "" && ctx.Err() == nil {
				report("update search: " + message)
			}
		}
	}
}

// round does what is due. Errors end up in the state, for the page.
func (s *updateSearch) round(ctx context.Context, asked, download bool) error {
	defer s.begin("", false)
	if s.h.trial() {
		return nil // the state of this start may be thrown away
	}
	if s.next != nil && !asked {
		if moved, err := s.next(ctx); moved || err != nil {
			return err
		}
	}
	pause, spread := s.rhythm()
	s.mu.Lock()
	set, st := s.settings(), s.state()
	if st.Next.IsZero() || st.Next.After(s.now().Add(pause+spread)) {
		// The first search comes at some moment, not when every appliance
		// has just started.
		st.Next = s.now().Add(rand.N(spread))
		if err := s.save(st); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	small := st.List != nil && st.List.Base != "" && s.misfit() == st.List.Version
	if small {
		// The complete package takes its place, without waiting a day.
		st.Whole, st.Tag, st.List, st.Done, st.Handed = s.h.system.Name, "", nil, 0, 0
		if err := s.save(st); err != nil {
			s.mu.Unlock()
			return err
		}
	}
	s.mu.Unlock()
	due := small || !set.NoSearch && !s.now().Before(st.Next)
	if !asked && !due && (st.Reason != "" || st.List == nil) {
		return nil
	}
	if asked && !download || due {
		if err := s.search(ctx, set); err != nil {
			return err
		}
		s.mu.Lock()
		st = s.state()
		s.mu.Unlock()
	}
	if ctx.Err() != nil || st.List == nil || !s.idle() || s.h.covers(s.have(), st.List.Version) {
		return nil
	}
	if !download && (st.Handed >= st.List.Version || st.Paused == st.List.Version || set.NoDownload || set.NoSearch && !asked) {
		return nil
	}
	return s.download(ctx, set, !download)
}

// settle records how a step ended. A change of the settings meanwhile wins.
func (s *updateSearch) settle(source updatesource.Source, err error, count func(*searchState) *int, change func(*searchState)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.settings().Source != source {
		return nil
	}
	st := s.state()
	st.Reason = reasonOf(err)
	if n := count(&st); err != nil {
		*n++
		wait := searchRetryMax
		if *n < 8 {
			wait = min(searchRetry<<(*n-1), searchRetryMax)
		}
		if s.h.channel() == sysupdate.Dev {
			wait = min(wait, searchRetry)
		}
		st.Next = s.now().Add(wait)
	} else {
		*n = 0
		change(&st)
	}
	return errors.Join(err, s.save(st))
}

func (s *updateSearch) search(ctx context.Context, set searchSettings) error {
	s.mu.Lock()
	have := s.h.system.Name
	if s.state().Whole == have {
		have = ""
	}
	s.mu.Unlock()
	work := ctx
	ctx, cancel := context.WithTimeout(work, searchTimeout)
	defer cancel()
	s.begin("search", false)
	var offer updatesource.Offer
	found := false
	client, err := updatesource.Open(set.Source)
	if err == nil {
		defer client.Close()
		offer, found, err = client.Latest(ctx, have, s.h.channel())
	}
	if work.Err() != nil {
		return nil // called off or stopping
	}
	return s.settle(set.Source, err, func(st *searchState) *int { return &st.Failed }, func(st *searchState) {
		st.At = s.now()
		pause, spread := s.rhythm()
		st.Next = st.At.Add(pause - spread/2 + rand.N(spread))
		if !found || !s.h.follows(offer.List.Version) {
			st.Tag, st.List, st.Done, st.Broken = "", nil, 0, 0
			_ = os.Remove(s.part())
			return
		}
		if st.List == nil || st.Tag != offer.Tag || !sameParts(*st.List, offer.List) {
			if st.Paused != offer.List.Version {
				st.Paused = 0
			}
			st.Tag, st.List, st.Done, st.Broken, st.Handed = offer.Tag, &offer.List, 0, 0, 0
			_ = os.Remove(s.part())
		}
	})
}

func sameParts(a, b sysupdate.PartList) bool {
	x, errX := a.Encode()
	y, errY := b.Encode()
	return errX == nil && errY == nil && string(x) == string(y)
}

var (
	errSearchRoom  = errors.New("no room for the update")
	errSearchStore = errors.New("update cannot be stored")
)

func reasonOf(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, updatesource.ErrTLS):
		return "tls"
	case errors.Is(err, updatesource.ErrAnswer), errors.Is(err, updatesource.ErrAddress):
		return "answer"
	case errors.Is(err, updatesource.ErrDamaged):
		return "damaged"
	case errors.Is(err, errSearchRoom):
		return "room"
	case errors.Is(err, updatesource.ErrConnect):
		return "connect"
	}
	return "store"
}

// download fetches the missing parts, joins them and hands the package over.
// Complete parts stay after an interruption.
func (s *updateSearch) download(ctx context.Context, set searchSettings, auto bool) error {
	s.begin("download", auto)
	s.mu.Lock()
	st := s.state()
	s.mu.Unlock()
	if st.List == nil {
		return nil
	}
	err := s.fetch(ctx, set, st)
	if ctx.Err() != nil {
		return nil // switched off or stopping; it goes on from here later
	}
	if err == nil {
		err = s.handOver(ctx)
		if errors.Is(err, errSearchBusy) {
			return nil // the next round tries again
		}
	}
	return s.settle(set.Source, err, func(st *searchState) *int { return &st.Broken }, func(now *searchState) {
		now.Handed, now.Done = st.List.Version, 0
	})
}

func (s *updateSearch) fetch(ctx context.Context, set searchSettings, st searchState) error {
	f, err := os.OpenFile(s.part(), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return errSearchStore
	}
	defer f.Close()
	var have int64
	for _, p := range st.List.Parts[:st.Done] {
		have += p.Bytes
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return errSearchStore
	}
	if info.Size() < have {
		have, st.Done = 0, 0
	}
	if free, err := s.h.free(s.h.dir); err != nil || uint64(st.List.Bytes-min(info.Size(), st.List.Bytes))+uploadReserve > free {
		return errSearchRoom
	}
	client, err := updatesource.Open(set.Source)
	if err != nil {
		return err
	}
	defer client.Close()
	offer := updatesource.Offer{Tag: st.Tag, List: *st.List}
	for i := st.Done; i < len(st.List.Parts); i++ {
		for try := 1; ; try++ {
			s.progress(have)
			if f.Truncate(have) != nil {
				return errSearchStore
			}
			at := &partWriter{f: f, at: have, moved: s.progress}
			if err = client.Fetch(ctx, offer, i, at); err == nil {
				break
			}
			if ctx.Err() != nil || try == partAttempts || at.failed {
				return err
			}
		}
		have += st.List.Parts[i].Bytes
		if f.Sync() != nil {
			return errSearchStore
		}
		if err = s.partDone(set.Source, st.Tag, i+1); err != nil {
			return err
		}
	}
	return nil
}

func (s *updateSearch) partDone(source updatesource.Source, tag string, done int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.state()
	if s.settings().Source != source || st.Tag != tag {
		return errSearchStore
	}
	st.Done = done
	if s.save(st) != nil {
		return errSearchStore
	}
	return nil
}

func (s *updateSearch) progress(bytes int64) {
	s.mu.Lock()
	s.got = bytes
	s.mu.Unlock()
}

type partWriter struct {
	f      *os.File
	at     int64
	moved  func(int64)
	failed bool
}

func (w *partWriter) Write(p []byte) (int, error) {
	n, err := w.f.WriteAt(p, w.at)
	w.at += int64(n)
	w.failed = err != nil
	w.moved(w.at)
	return n, err
}

var errSearchBusy = errors.New("another update step is running")

// handOver puts the package where an uploaded one goes and asks for the same
// check. It never replaces a package that somebody is working with.
func (s *updateSearch) handOver(ctx context.Context) error {
	if !s.h.upload.TryLock() {
		return errSearchBusy
	}
	defer s.h.upload.Unlock()
	if !s.idle() {
		return errSearchBusy
	}
	if os.Rename(s.part(), s.h.file().target()) != nil {
		return errSearchStore
	}
	return s.hand(ctx)
}

// packageHere is the version of a checked package, or 0.
func packageHere(st sysupdate.Status) int64 {
	if next := updateNext(st); st.Release != nil && (next == sysupdate.ActionPrepare || next == sysupdate.ActionStart) {
		return st.Release.Version
	}
	return 0
}

// packageMisfit is the version of a small package that was refused because the
// files of this system differ, or 0.
func packageMisfit(st sysupdate.Status) int64 {
	if st.State == sysupdate.Failed && st.Reason == "base" && st.Release != nil {
		return st.Release.Version
	}
	return 0
}

// searchIdle: the helper is not working and no restart is on its way.
func (b *browserUI) searchIdle() bool {
	st := b.updates.look(time.Now().UTC())
	return st.State != sysupdate.Working && st.State != sysupdate.Trying && !b.power.waiting() && !b.updates.trial()
}

// searchHand asks the helper in the name of the search.
func (b *browserUI) searchHand(ctx context.Context) error {
	if last, ok := b.updates.report(); ok {
		_ = b.store.CompleteSystemChange(ctx, last.actor, last.change, last.ok, last.at)
	}
	if b.updates.send(sysupdate.ActionCheck, searchActor, time.Now().UTC()) != nil {
		return errSearchStore
	}
	return nil
}

// searchView is the part of the page about the source.
type searchView struct {
	Address          string
	Insecure, Secure bool // Secure: the address is https
	Search, Download bool
	Last, Reason     string
	Found, Size      string // version that is offered
	Small            bool   // only the changed files of it
	Running          string // "", "search" or "download"
	Auto             bool   // the download began by itself
	Percent          int
	Done             string
	Fetchable        bool
	Paused, Broken   bool // the download was stopped, or it failed
	Current          bool // answered, and nothing newer there
}

func (b *browserUI) searchView(v browserView, st sysupdate.Status) *searchView {
	s := b.search
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	set, found := s.settings(), s.state()
	out := &searchView{Address: set.Address, Insecure: set.Insecure, Secure: strings.HasPrefix(set.Address, "https:"), Search: !set.NoSearch, Download: !set.NoDownload, Running: s.at(), Auto: s.auto, Reason: searchReason(found.Reason)}
	if !found.At.IsZero() {
		out.Last = v.Date(found.At)
	}
	if found.List == nil {
		out.Current = out.Last != "" && out.Reason == ""
		return out
	}
	out.Found, out.Size, out.Small = found.List.Name, v.size(float64(found.List.Bytes)), found.List.Base != ""
	out.Paused, out.Broken = found.Paused == found.List.Version, found.Broken > 0
	if out.Running == "download" {
		out.Percent = int(s.got * 100 / found.List.Bytes)
		out.Done = v.size(float64(s.got))
	}
	// A package that is already here only needs the next step.
	out.Fetchable = out.Running == "" && !s.h.covers(packageHere(st), found.List.Version) && st.State != sysupdate.Working && st.State != sysupdate.Trying
	return out
}

func searchReason(reason string) string {
	switch reason {
	case "":
		return ""
	case "connect":
		return "Die Adresse ist nicht erreichbar."
	case "tls":
		return "Das Zertifikat der Adresse ist ungültig."
	case "answer":
		return "Unter der Adresse gibt es keine lesbare Liste von Versionen."
	case "damaged":
		return "Ein Teil des Updates kam mehrfach beschädigt an."
	case "room":
		return "Für das Update fehlt auf der Appliance der Platz."
	}
	return "Das Update konnte nicht gespeichert werden."
}

// searchPoint tells on the overview that a version waits for a click.
func (b *browserUI) searchPoint(v browserView) (browserOpenPoint, bool) {
	if b.search == nil || !v.CanManage || b.recovery || b.updates.trial() {
		return browserOpenPoint{}, false
	}
	st := b.updates.look(time.Now().UTC())
	name := ""
	if b.updates.follows(packageHere(st)) && st.State != sysupdate.Returned {
		name = st.Release.Name
	} else {
		b.search.mu.Lock()
		if found := b.search.state(); found.List != nil && found.Handed < found.List.Version && st.State != sysupdate.Returned {
			name = found.List.Name
		}
		b.search.mu.Unlock()
	}
	if name == "" {
		return browserOpenPoint{}, false
	}
	return browserOpenPoint{State: "attention", Text: v.Text("Neue Version") + " " + name, Href: "/admin/system/updates"}, true
}

// searchStep serves the four forms about the source.
func (b *browserUI) searchStep(ctx context.Context, c state.VaultCaller, actor, step string, form func(string) string) (int, string) {
	s := b.search
	if step == "stop" {
		if b.store.RequestSystemChange(ctx, c, state.SystemChange{Subject: "update-stop"}) != nil {
			return 503, systemNotRecorded
		}
		if s.pause() != nil {
			return 503, "Die Einstellungen konnten nicht gespeichert werden."
		}
		return 200, ""
	}
	if step != "source" {
		if step == "download" {
			if !b.searchIdle() {
				return 409, "Dieser Schritt ist gerade nicht möglich."
			}
			if b.store.RequestSystemChange(ctx, c, state.SystemChange{Subject: "update-download"}) != nil {
				return 503, systemNotRecorded
			}
		}
		if !s.ask(step == "download") {
			return 409, "Die Suche läuft schon."
		}
		return 200, ""
	}
	// Without https there is no certificate to ignore.
	secure := !strings.HasPrefix(strings.ToLower(strings.TrimSpace(form("source"))), "http:")
	source, err := updatesource.Parse(form("source"), secure && form("insecure") == "on")
	if err != nil {
		return 422, "Die Adresse ist ungültig. Sie beginnt mit https:// und endet mit Besitzer und Repository. http:// geht nur mit einer privaten IP-Adresse."
	}
	change := state.SystemChange{Subject: "update-source"}
	if b.store.RequestSystemChange(ctx, c, change) != nil {
		return 503, systemNotRecorded
	}
	err = s.choose(searchSettings{Source: source, NoSearch: form("search") != "on", NoDownload: form("download") != "on"})
	_ = b.store.CompleteSystemChange(ctx, actor, change, err == nil, time.Now())
	if err != nil {
		return 503, "Die Einstellungen konnten nicht gespeichert werden."
	}
	return 200, ""
}
