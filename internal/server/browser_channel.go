package server

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
	"ur-backupos/internal/sysupdate"
)

const (
	// autoActor stands in the audit ledger for a build that installs itself.
	autoActor = "update-auto"
	autoFile  = "auto.json"
	// autoPace is how soon the next step of such a build follows.
	autoPace = 10 * time.Second
	// autoRetry follows a start that another system task held up.
	autoRetry = 15 * time.Minute
	devPause  = 3 * time.Minute
	devSpread = time.Minute
)

// autoState is kept apart from the settings of the search: a version before the
// channels existed would not read those with more in them.
type autoState struct {
	Format int  `json:"format"`
	On     bool `json:"on,omitempty"`
	// Tried is the version that was started last or came back. Each one gets
	// a single attempt; a failed build never comes again by itself.
	Tried int64 `json:"tried,omitempty"`
}

// channel is what the root helper reported. It decides what is searched for;
// what may be installed is decided by the helper from its own record.
func (h *updateHandoff) channel() string {
	if st, ok := h.channelStatus(); ok {
		return st.Channel
	}
	return sysupdate.Stable
}

func (h *updateHandoff) channelStatus() (st sysupdate.ChannelStatus, ok bool) {
	data, err := spool.Read(filepath.Join(h.dir, sysupdate.ChannelFile), 4<<10)
	ok = err == nil && strictjson.Decode(data, &st) == nil && st.Valid()
	return st, ok
}

// hasDev: this image knows the key of the development builds.
func (h *updateHandoff) hasDev() bool {
	_, err := os.Stat(filepath.Join(systemShare, "update-root-dev.json"))
	return err == nil
}

func (h *updateHandoff) follows(version int64) bool {
	return version > 0 && sysupdate.Follows(h.system.Version, version, h.channel())
}

// covers: the package that is here makes the offered version superfluous. One
// that this system no longer follows does not.
func (h *updateHandoff) covers(here, offered int64) bool {
	return here == offered || here > offered && h.follows(here)
}

// chosen ends the wait for an answer about the channel; ok tells that a new
// one is in force since then.
func (h *updateHandoff) chosen(now time.Time) (r systemReport, answered, ok bool) {
	h.mu.Lock()
	asked := h.asked
	h.mu.Unlock()
	st, known := h.channelStatus()
	if known {
		r = systemReport{actor: st.Actor, change: state.SystemChange{Subject: "update-channel-" + st.Asked}, ok: st.Reason == "", at: st.At}
	}
	if asked.Action != sysupdate.ActionDev && asked.Action != sysupdate.ActionStable {
		return r, known, false
	}
	ok = known && !st.At.Before(asked.At)
	if !ok {
		if now.Sub(asked.At) <= updateAnswer {
			return r, false, false
		}
		r = systemReport{actor: asked.Actor, change: state.SystemChange{Subject: "update-" + asked.Action}, at: asked.At}
	}
	h.mu.Lock()
	if h.asked == asked {
		h.asked, h.silent = sysupdate.Request{}, !ok
	}
	h.mu.Unlock()
	return r, true, ok && st.Reason == ""
}

// channelView is what the page shows about the channel. The forms follow what
// was asked for last, the facts what is in force.
type channelView struct {
	Name         string
	Choice, Dev  bool
	Builds, Auto bool
	Waiting      bool
	Reason       string
}

func (b *browserUI) channelView(typed url.Values) *channelView {
	h := b.updates
	if h == nil || b.search == nil {
		return nil
	}
	st, known := h.channelStatus()
	h.mu.Lock()
	asked, silent := h.asked, h.silent
	h.mu.Unlock()
	v := &channelView{Name: "Stable", Dev: h.channel() == sysupdate.Dev, Auto: b.search.autoState().On}
	if v.Dev {
		v.Name = "Dev"
	}
	v.Choice = v.Dev || h.hasDev()
	switch about := asked.Action == sysupdate.ActionDev || asked.Action == sysupdate.ActionStable; {
	case about && (!known || st.At.Before(asked.At)):
		v.Waiting, v.Dev = true, asked.Action == sysupdate.ActionDev
	case !about && silent:
		v.Reason = updateReason("silent")
	case known && st.Reason != "":
		v.Reason = updateReason(st.Reason)
	}
	v.Builds = v.Dev
	switch {
	case typed.Has("channel"):
		v.Dev = typed.Get("channel") == sysupdate.Dev
	case typed != nil:
		v.Auto = typed.Get("auto") == "on"
	}
	return v
}

// OnDev reports whether development builds are searched for.
func (u *browserUpdateView) OnDev() bool { return u.Channel != nil && u.Channel.Name == "Dev" }

// channelReporter records what the helper answered and looks at once for
// versions of the new channel.
type channelReporter struct{ b *browserUI }

func (c channelReporter) report() (systemReport, bool) {
	r, answered, changed := c.b.updates.chosen(time.Now().UTC())
	if changed && c.b.search != nil && !c.b.search.settings().NoSearch {
		c.b.search.ask(false)
	}
	return r, answered
}

// origin names where an offer comes from; the channels do not share one.
func (s *updateSearch) origin() string {
	address := s.settings().Address
	if s.h.channel() == sysupdate.Dev {
		address += "#dev"
	}
	return address
}

// rhythm is the time between two searches and how far it varies.
func (s *updateSearch) rhythm() (pause, spread time.Duration) {
	if s.h.channel() == sysupdate.Dev {
		return devPause, devSpread
	}
	return searchPause, searchSpread
}

func (s *updateSearch) pace(every time.Duration) time.Duration {
	if s.h.channel() == sysupdate.Dev && s.autoState().On {
		return min(every, autoPace)
	}
	return every
}

func (s *updateSearch) autoState() autoState {
	var a autoState
	data, err := spool.Read(filepath.Join(s.dir, autoFile), 4<<10)
	if err != nil || strictjson.Decode(data, &a) != nil || a.Format != searchFormat {
		return autoState{}
	}
	return a
}

func (s *updateSearch) saveAuto(change func(*autoState)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.autoState()
	a.Format = searchFormat
	change(&a)
	return spool.Write(filepath.Join(s.dir, autoFile), a, 0o600)
}

// nextBuild prepares and starts what the search brought, if an administrator
// wants that on this development system. Packages that a person uploaded or
// prepared stay with that person.
func (b *browserUI) nextBuild(ctx context.Context) (bool, error) {
	h, s := b.updates, b.search
	if h.channel() != sysupdate.Dev || !s.autoState().On || !b.searchIdle() {
		return false, nil
	}
	now := time.Now().UTC()
	st := h.look(now)
	if st.Release == nil {
		return false, nil
	}
	version := st.Release.Version
	tried := s.autoState().Tried == version
	if st.State == sysupdate.Returned && !tried {
		return false, s.saveAuto(func(a *autoState) { a.Tried = version })
	}
	if !h.follows(version) {
		return false, nil
	}
	held := st.State == sysupdate.Failed && st.Action == sysupdate.ActionStart && st.Reason == "busy" && now.Sub(st.At) > autoRetry
	switch {
	case st.State == sysupdate.Checked && st.Actor == searchActor && !tried:
		return b.prepareBuild(ctx, st, now)
	case st.Actor == autoActor && (st.State == sysupdate.Prepared && !tried || held):
		if s.saveAuto(func(a *autoState) { a.Tried = version }) != nil {
			return false, errSearchStore
		}
		return b.power.startBuild(ctx, updateDetail(st.Release), now), nil
	}
	return false, nil
}

func (b *browserUI) prepareBuild(ctx context.Context, st sysupdate.Status, now time.Time) (bool, error) {
	h := b.updates
	if !h.upload.TryLock() {
		return false, nil
	}
	defer h.upload.Unlock()
	// Somebody may have been faster.
	if again := h.look(now); again.State != st.State || !again.At.Equal(st.At) || b.power.waiting() {
		return false, nil
	}
	if last, ok := h.report(); ok {
		_ = b.store.CompleteSystemChange(ctx, last.actor, last.change, last.ok, last.at)
	}
	if h.send(sysupdate.ActionPrepare, autoActor, now) != nil {
		return false, errSearchStore
	}
	return true, nil
}

// startBuild waits for the running jobs like a click on "Jetzt starten". It is
// on record before new jobs are held back.
func (h *powerHandoff) startBuild(ctx context.Context, detail string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pending != nil || h.store.CompleteSystemChange(ctx, autoActor, state.SystemChange{Subject: powerSubject(powerUpdate), Detail: detail}, true, now) != nil {
		return false
	}
	h.store.HoldIntake()
	h.pending, h.problem = &powerRequest{action: powerUpdate, actor: autoActor, since: now}, ""
	return true
}

// channelStep serves the two forms about the channel. Both ask for the second
// factor: the first lets another key in, the second gives up the question
// before every start.
func (b *browserUI) channelStep(r *http.Request, c state.VaultCaller, v browserView, step string) (int, string) {
	const impossible = "Dieser Schritt ist gerade nicht möglich."
	h, now := b.updates, time.Now().UTC()
	want := r.PostForm.Get("channel")
	switch {
	case h == nil || b.search == nil || b.power == nil:
		return http.StatusNotFound, "Updates sind auf diesem System nicht eingerichtet."
	case !v.CanManage:
		return http.StatusForbidden, "Updates benötigen Administratorrechte."
	case step == "channel" && want != sysupdate.Stable && want != sysupdate.Dev:
		return http.StatusBadRequest, "Diese Anfrage ist ungültig."
	case step == "channel" && want == sysupdate.Dev && !h.hasDev(), h.trial():
		return http.StatusConflict, impossible
	}
	if status, problem := b.confirmProof(r, c, v, now); problem != "" {
		return status, problem
	}
	if step == "auto" {
		change := state.SystemChange{Subject: "update-auto"}
		if b.store.RequestSystemChange(r.Context(), c, change) != nil {
			return http.StatusServiceUnavailable, systemNotRecorded
		}
		err := b.search.saveAuto(func(a *autoState) { a.On = r.PostForm.Get("auto") == "on" })
		_ = b.store.CompleteSystemChange(r.Context(), v.Principal.ID, change, err == nil, now)
		if err != nil {
			return http.StatusServiceUnavailable, "Die Einstellungen konnten nicht gespeichert werden."
		}
		return http.StatusOK, ""
	}
	if !h.upload.TryLock() {
		return http.StatusConflict, impossible
	}
	defer h.upload.Unlock()
	// The last answer about the channel may be there and not yet on record.
	if last, ok := (channelReporter{b}).report(); ok {
		_ = b.store.CompleteSystemChange(r.Context(), last.actor, last.change, last.ok, last.at)
	}
	if !b.searchIdle() {
		return http.StatusConflict, impossible
	}
	action := sysupdate.ActionStable
	if want == sysupdate.Dev {
		action = sysupdate.ActionDev
	}
	if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "update-" + action}) != nil {
		return http.StatusServiceUnavailable, systemNotRecorded
	}
	// A transfer of the old channel ends here; what it had is not used.
	if b.search.pause() != nil || h.send(action, v.Principal.ID, now) != nil {
		return http.StatusServiceUnavailable, "Anfrage konnte nicht abgelegt werden."
	}
	return http.StatusOK, ""
}
