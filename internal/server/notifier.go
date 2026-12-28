package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"ur-backupos/internal/access"
	"ur-backupos/internal/diskhealth"
	"ur-backupos/internal/notify"
	"ur-backupos/internal/secrets"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/storageprov"
	"ur-backupos/internal/strictjson"
)

const (
	notifySettingsFile = "settings.json"
	notifyStateFile    = "state.json"
	notifyFormat       = 1
	notifyEvery        = time.Minute
	notifySend         = 30 * time.Second
	notifyMaxBackoff   = time.Hour
	// A pool that is just being opened after a start is no failure.
	notifyDiskAfter = 5 * time.Minute
)

type notifyEvent string

const (
	notifyFailed  notifyEvent = "backup-failed"
	notifyQuota   notifyEvent = "storage-limit"
	notifyOverdue notifyEvent = "backup-overdue"
	notifyDisk    notifyEvent = "disk"
	notifySmart   notifyEvent = "disk-health"
	notifyStorage notifyEvent = "storage"
	notifyRecords notifyEvent = "records"
	notifyCert    notifyEvent = "certificate"
)

// notifyEvents are the rules of the page, in its order.
var notifyEvents = []struct {
	Event notifyEvent
	Label string
}{
	{notifyFailed, "Backup fehlgeschlagen"},
	{notifyQuota, "Speicherlimit erreicht"},
	{notifyOverdue, "Backup überfällig"},
	{notifyDisk, "Platte fehlt"},
	{notifySmart, "Platte auffällig"},
	{notifyStorage, "Speicher zu 80 % belegt"},
	{notifyRecords, "Verzeichnis zu 80 % belegt"},
	{notifyCert, "Zertifikat läuft in 30 Tagen ab"},
}

// notifySettings is written by the console only. Passwords and the webhook
// address are sealed to the key of the vault.
type notifySettings struct {
	Format  int          `json:"format"`
	Changed time.Time    `json:"changed"`
	Mail    *notifyMail  `json:"mail,omitempty"`
	Hook    *notifyHook  `json:"hook,omitempty"`
	Off     []notifyRule `json:"off,omitempty"`
}

type notifyMail struct {
	notify.Mail
	Language string `json:"language"`
	Password []byte `json:"password,omitempty"`
}

type notifyHook struct {
	Host     string `json:"host"`
	Language string `json:"language"`
	URL      []byte `json:"url"`
}

type notifyRule struct {
	Event   notifyEvent `json:"event"`
	Channel string      `json:"channel"`
}

func (s notifySettings) on(e notifyEvent, channel string) bool {
	return !slices.Contains(s.Off, notifyRule{e, channel})
}

// notifyState is what the watcher remembers. Losing it repeats messages, it
// never suppresses one.
type notifyState struct {
	Format   int                       `json:"format"`
	Since    map[string]time.Time      `json:"since"`
	Channels map[string]*notifyChannel `json:"channels"`
}

type notifyChannel struct {
	// Sent maps what was reported to the state it was in.
	Sent   map[string]string `json:"sent"`
	OK     time.Time         `json:"ok,omitzero"`
	Tried  time.Time         `json:"tried,omitzero"`
	Failed int               `json:"failed,omitempty"`
	Error  notify.Failure    `json:"error,omitempty"`
}

// notifyCondition is something that is wrong now. A new Token is reported
// again, for example the next failed job.
type notifyCondition struct {
	Event      notifyEvent
	Key, Token string
	After      time.Duration
	Text       func(browserView) (title, detail string)
}

type notifier struct {
	dir, identity string
	ui            *browserUI
	sender        notify.Sender
	certificates  []certificateEntry
	now           func() time.Time
	plans         func(context.Context) ([]notifyPlan, error)

	mu      sync.Mutex // settings
	testing sync.Mutex
}

func newNotifier(dir, identity string, ui *browserUI) (*notifier, error) {
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || !filepath.IsAbs(identity) {
		return nil, errors.New("invalid notification directory")
	}
	if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, errors.New("invalid notification directory")
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("invalid notification directory")
	}
	n := &notifier{dir: dir, identity: identity, ui: ui, now: func() time.Time { return time.Now().UTC() }}
	n.plans = n.storedPlans
	return n, nil
}

func (n *notifier) settings() (notifySettings, error) {
	s := notifySettings{Format: notifyFormat}
	data, err := spool.Read(filepath.Join(n.dir, notifySettingsFile), 64<<10)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil || strictjson.Decode(data, &s) != nil || s.Format != notifyFormat {
		return notifySettings{}, errors.New("notification settings unreadable")
	}
	return s, nil
}

// change edits the settings in one step.
func (n *notifier) change(edit func(*notifySettings) error) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	s, err := n.settings()
	if err != nil {
		// Unreadable settings are replaced; the page shows them as empty.
		s = notifySettings{Format: notifyFormat}
	}
	if err = edit(&s); err != nil {
		return err
	}
	s.Changed = n.now()
	return spool.Write(filepath.Join(n.dir, notifySettingsFile), s, 0o600)
}

func (n *notifier) state() notifyState {
	st := notifyState{}
	data, err := spool.Read(filepath.Join(n.dir, notifyStateFile), 1<<20)
	// Its keys are IDs, so the strict reader for contracts does not apply.
	if err != nil || json.Unmarshal(data, &st) != nil || st.Format != notifyFormat {
		st = notifyState{Format: notifyFormat}
	}
	if st.Since == nil {
		st.Since = map[string]time.Time{}
	}
	if st.Channels == nil {
		st.Channels = map[string]*notifyChannel{}
	}
	return st
}

// sealedValue names its use, so a password cannot be moved to another server
// by editing the file.
type sealedValue struct {
	For   string `json:"for"`
	Value string `json:"value"`
}

func mailUse(m notify.Mail) string {
	return "mail " + m.Host + " " + strconv.Itoa(m.Port) + " " + m.User
}
func hookUse(host string) string { return "webhook " + host }

func (n *notifier) seal(use, value string) ([]byte, error) {
	identity, err := secrets.ReadIdentity(n.identity)
	if err != nil {
		return nil, err
	}
	recipient, err := secrets.RecipientOf(identity)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(sealedValue{use, value})
	if err != nil {
		return nil, err
	}
	defer clear(plain)
	return secrets.Seal(plain, recipient)
}

func (n *notifier) open(use string, sealed []byte) (string, error) {
	identity, err := secrets.ReadIdentity(n.identity)
	if err != nil {
		return "", err
	}
	plain, err := secrets.Unseal(sealed, identity)
	if err != nil {
		return "", err
	}
	defer clear(plain)
	var v sealedValue
	if strictjson.Decode(plain, &v) != nil || v.For != use {
		return "", errors.New("sealed value belongs elsewhere")
	}
	return v.Value, nil
}

func (n *notifier) send(ctx context.Context, s notifySettings, channel string, msg notify.Message) error {
	ctx, cancel := context.WithTimeout(ctx, notifySend)
	defer cancel()
	if channel == "mail" {
		password := ""
		if len(s.Mail.Password) != 0 {
			var err error
			if password, err = n.open(mailUse(s.Mail.Mail), s.Mail.Password); err != nil {
				return notify.FailedMalformed
			}
		}
		return n.sender.SendMail(ctx, s.Mail.Mail, password, msg)
	}
	address, err := n.open(hookUse(s.Hook.Host), s.Hook.URL)
	if err != nil {
		return notify.FailedMalformed
	}
	return n.sender.SendHook(ctx, address, msg)
}

func (n *notifier) view(language string) browserView {
	return browserView{Language: language, Zone: n.ui.zone()}
}

func (n *notifier) message(v browserView, events []notify.Event) notify.Message {
	device, err := os.Hostname()
	if err != nil {
		device = "ur-backupos"
	}
	msg := notify.Message{Device: device, At: n.now(), Events: events, Subject: device + ": " + events[0].Title}
	if len(events) > 1 {
		msg.Subject = device + ": " + v.Number(len(events)) + " " + v.Text("Meldungen")
	}
	var b strings.Builder
	for _, e := range events {
		b.WriteString(e.Title + "\n")
		if e.Detail != "" {
			b.WriteString(e.Detail + "\n")
		}
		b.WriteString("\n")
	}
	b.WriteString("https://" + n.ui.host + "/admin/overview\n")
	msg.Text = b.String()
	return msg
}

// notifyPlan is a backup plan as the overview sees it.
type notifyPlan struct {
	machineNights
	id, source string
	scheduled  bool
}

func (n *notifier) storedPlans(ctx context.Context) ([]notifyPlan, error) {
	snapshot, err := n.ui.store.Snapshot(ctx)
	if err != nil {
		return nil, err
	}
	schedules, err := n.ui.store.Schedules(ctx)
	if err != nil {
		return nil, err
	}
	pools, err := n.ui.store.JobPools(ctx)
	if err != nil {
		return nil, err
	}
	scheduled := scheduledPlans(schedules, pools)
	byPolicy := map[string][]visibleJob{}
	for _, j := range visibleJobs(snapshot, access.Principal{ID: "notifications", Role: access.Administrator}) {
		if j.Kind == "backup" {
			byPolicy[j.PolicyID] = append(byPolicy[j.PolicyID], j)
		}
	}
	now := n.now()
	nights, _ := nightHistory(nil, nil, nil, nil, nil, now, time.UTC)
	var out []notifyPlan
	for _, p := range snapshot.Policies {
		out = append(out, notifyPlan{planNights(byPolicy[p.ID], nights, nil, scheduled[p.ID], now, time.UTC), p.ID, p.SourceID, scheduled[p.ID]})
	}
	return out, nil
}

// look lists what is wrong. hold names keys whose state cannot be told right
// now; what was reported about them stays as it is.
func (n *notifier) look(ctx context.Context) (found []notifyCondition, hold func(string) bool, err error) {
	now := n.now()
	held, silent := []string{}, []string{} // silent: every key of an event
	plans, err := n.plans(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range plans {
		plan := p.machineNights
		last := func(v browserView) string {
			text := v.Text("Backupplan") + " " + p.id + ". "
			if plan.LastOK == 0 {
				return text + v.Text("Noch kein erfolgreiches Backup")
			}
			return text + v.Text("Letztes Backup") + " " + v.UnixDate(plan.LastOK)
		}
		switch plan.Current {
		case machineRuns, machineUnclear:
			held = append(held, string(notifyFailed)+"/"+p.id, string(notifyQuota)+"/"+p.id, string(notifyOverdue)+"/"+p.id)
		case machineFailed:
			if plan.Cause == "quota" {
				// Its own event: the way out is a higher limit, not another attempt.
				found = append(found, notifyCondition{Event: notifyQuota, Key: p.id, Token: plan.LastJob, Text: func(v browserView) (string, string) {
					return v.Text("Speicherlimit erreicht") + ": " + p.source, last(v)
				}})
				continue
			}
			found = append(found, notifyCondition{Event: notifyFailed, Key: p.id, Token: plan.LastJob, Text: func(v browserView) (string, string) {
				detail := last(v)
				if plan.Cause != "" {
					detail = v.Text(failureClassLabel(plan.Cause)) + ". " + detail
				}
				return v.Text("Backup fehlgeschlagen") + ": " + p.source, detail
			}})
		case machineOverdue, machineNoBackup:
			if !p.scheduled {
				continue
			}
			c := notifyCondition{Event: notifyOverdue, Key: p.id, Token: strconv.FormatInt(plan.LastOK, 10), Text: func(v browserView) (string, string) {
				return v.Text("Backup überfällig") + ": " + p.source, last(v)
			}}
			if plan.Current == machineNoBackup {
				c.After = secureFor
			}
			found = append(found, c)
		}
	}
	if n.ui.poolInSetup() {
		held = append(held, string(notifyDisk)+"/pool")
	} else if w := n.ui.poolHealth; w != nil {
		h := w.health(ctx)
		switch h.State {
		case storageprov.PoolUnknown:
			held = append(held, string(notifyDisk)+"/pool")
		case storageprov.PoolComplete:
		default:
			found = append(found, notifyCondition{Event: notifyDisk, Key: "pool", Token: fmt.Sprintf("%s %v", h.State, h.Missing), After: notifyDiskAfter, Text: func(v browserView) (string, string) {
				view := poolHealthView(v, h)
				return view.Text, view.detail()
			}})
		}
	}
	// Growing numbers are no news; a worse verdict of the same disk is.
	if disks, _, ok := n.ui.disks(now); ok {
		for _, d := range disks {
			key := d.Serial
			if key == "" {
				key = d.place
			}
			if d.bad() {
				found = append(found, notifyCondition{Event: notifySmart, Key: key, Token: string(d.Verdict()), Text: func(v browserView) (string, string) {
					return d.title(v), d.detail(v)
				}})
			} else if d.Verdict() == diskhealth.Unknown {
				held = append(held, string(notifySmart)+"/"+key)
			}
		}
	} else {
		silent = append(silent, string(notifySmart)+"/")
	}
	// 80 and 95 % are reported once each. A few percent below keep them, so a
	// storage at the limit does not report itself again and again.
	if used, ok := n.ui.storageUsed(ctx, now); !ok {
		held = append(held, "storage/80", "storage/95")
	} else {
		full := func(key string) {
			found = append(found, notifyCondition{Event: notifyStorage, Key: key, Text: func(v browserView) (string, string) {
				return v.Text("Speicher") + ": " + v.Number(used) + " % " + v.Text("belegt"), ""
			}})
		}
		switch {
		case used >= 95:
			full("95")
			held = append(held, "storage/80")
		case used >= 80:
			full("80")
		}
		if used >= 92 {
			held = append(held, "storage/95")
		}
		if used >= 77 {
			held = append(held, "storage/80")
		}
	}
	if use, err := n.ui.ledgers(ctx, now); err != nil {
		silent = append(silent, string(notifyRecords)+"/")
	} else {
		for _, u := range use {
			key, used := u.Name+"-80", u.Percent()
			if used >= 95 {
				key = u.Name + "-95"
			}
			if u.Warn() {
				found = append(found, notifyCondition{Event: notifyRecords, Key: key, Text: func(v browserView) (string, string) { return ledgerText(v, u) }})
			}
			if used >= 77 {
				held = append(held, string(notifyRecords)+"/"+u.Name+"-80")
			}
			if used >= 92 {
				held = append(held, string(notifyRecords)+"/"+u.Name+"-95")
			}
		}
	}
	for _, c := range n.certificates {
		cert, err := c.read()
		if err != nil {
			held = append(held, "certificate/"+c.key+"-30", "certificate/"+c.key+"-7")
			continue
		}
		left := cert.NotAfter.Sub(now)
		if left > certificateNotice(c.key) {
			continue
		}
		key := c.key + "-30"
		if left <= 7*24*time.Hour {
			key = c.key + "-7"
		}
		found = append(found, notifyCondition{Event: notifyCert, Key: key, Token: cert.SerialNumber.String(), Text: func(v browserView) (string, string) {
			title := v.Text("Zertifikat läuft ab")
			if left <= 0 {
				title = v.Text("Zertifikat abgelaufen")
			}
			return title + ": " + v.Text(c.label), v.Text("Gültig bis") + " " + v.Date(cert.NotAfter)
		}})
	}
	return found, func(key string) bool {
		return slices.Contains(held, key) || slices.ContainsFunc(silent, func(event string) bool { return strings.HasPrefix(key, event) })
	}, nil
}

func (c notifyCondition) id() string { return string(c.Event) + "/" + c.Key }

func notifyBackoff(failed int) time.Duration {
	return min(time.Minute<<min(max(failed-1, 0), 10), notifyMaxBackoff)
}

// tick reports what is new. A message counts as sent only once the other side
// took it; until then it is tried again.
func (n *notifier) tick(ctx context.Context) error {
	s, err := n.settings()
	if err != nil {
		return err
	}
	st := n.state()
	channels := []struct {
		name, language string
	}{}
	if s.Mail != nil {
		channels = append(channels, struct{ name, language string }{"mail", s.Mail.Language})
	} else {
		delete(st.Channels, "mail")
	}
	if s.Hook != nil {
		channels = append(channels, struct{ name, language string }{"hook", s.Hook.Language})
	} else {
		delete(st.Channels, "hook")
	}
	if len(channels) == 0 {
		return nil
	}
	found, hold, err := n.look(ctx)
	if err != nil {
		return err
	}
	now := n.now()
	since := map[string]time.Time{}
	standing := found[:0]
	for _, c := range found {
		mark := c.id() + " " + c.Token
		since[mark] = now
		if at, ok := st.Since[mark]; ok && !at.After(now) {
			since[mark] = at
		}
		if now.Sub(since[mark]) >= c.After {
			standing = append(standing, c)
		}
	}
	// What cannot be told now keeps its waiting time too.
	for mark, at := range st.Since {
		if key, _, _ := strings.Cut(mark, " "); hold(key) && since[mark].IsZero() {
			since[mark] = at
		}
	}
	st.Since = since
	pending := func(key string) bool {
		return slices.ContainsFunc(found, func(c notifyCondition) bool { return c.id() == key })
	}
	for _, channel := range channels {
		ch := st.Channels[channel.name]
		if ch == nil {
			ch = &notifyChannel{}
			st.Channels[channel.name] = ch
		}
		if ch.Sent == nil {
			ch.Sent = map[string]string{}
		}
		for key := range ch.Sent {
			event, _, _ := strings.Cut(key, "/")
			if !s.on(notifyEvent(event), channel.name) || !hold(key) && !pending(key) {
				delete(ch.Sent, key)
			}
		}
		var due []notifyCondition
		var events []notify.Event
		v := n.view(channel.language)
		for _, c := range standing {
			if token, ok := ch.Sent[c.id()]; s.on(c.Event, channel.name) && (!ok || token != c.Token) {
				title, detail := c.Text(v)
				due, events = append(due, c), append(events, notify.Event{Kind: string(c.Event), Title: title, Detail: detail})
			}
		}
		if len(due) == 0 {
			ch.Failed, ch.Error = 0, ""
			continue
		}
		if ch.Failed > 0 && now.Sub(ch.Tried) < notifyBackoff(ch.Failed) && !s.Changed.After(ch.Tried) {
			continue
		}
		ch.Tried = now
		if err := n.send(ctx, s, channel.name, n.message(v, events)); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			ch.Failed, ch.Error = min(ch.Failed+1, 1000), notify.FailedConnect
			errors.As(err, &ch.Error)
			continue
		}
		ch.OK, ch.Failed, ch.Error = now, 0, ""
		for _, c := range due {
			ch.Sent[c.id()] = c.Token
		}
	}
	return spool.Write(filepath.Join(n.dir, notifyStateFile), st, 0o600)
}

func (n *notifier) watch(ctx context.Context, every time.Duration, report func(string)) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	failed := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		err := n.tick(ctx)
		if err != nil && ctx.Err() == nil && !failed {
			report("notifications not checked")
		}
		failed = err != nil
	}
}

// storageUsed is how full the storage is in percent.
func (b *browserUI) storageUsed(ctx context.Context, now time.Time) (int, bool) {
	obs, err := b.storage(ctx)
	if err != nil || now.Sub(obs.ObservedAt) > storageObservationLifetime {
		return 0, false
	}
	free, total, ok := obs.capacity()
	if !ok || total <= 0 {
		return 0, false
	}
	return int((total - free) * 100 / total), true
}
