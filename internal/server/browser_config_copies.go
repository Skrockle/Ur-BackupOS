package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"ur-backupos/internal/configbackup"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

const (
	configCopyPath = configPath + "/restore/copy"
	configCopyFile = "copied.json"
	configCopyLook = time.Minute
	// A change waits for the next quarter of an hour, a quiet day gets one copy.
	configCopyPause = 15 * time.Minute
	configCopyDaily = 24 * time.Hour
	configCopyRetry = 5 * time.Minute
	configCopyOld   = 48 * time.Hour
)

// browserConfigCopies is what was copied without anyone asking.
type browserConfigCopies struct {
	Last, Local, Pool string
	Problem           string
	Choice            []browserConfigCopy
}

type browserConfigCopy struct {
	Name, Text string
	Chosen     bool
}

func (h *configHandoff) copies() (configbackup.CopyStatus, bool) {
	var st configbackup.CopyStatus
	data, err := spool.Read(h.at(configbackup.CopyStatusFile), 64<<10)
	return st, err == nil && strictjson.Decode(data, &st) == nil
}

// copyMark covers the history as well: a copy is what lists the backups that
// were made after the last download.
func (h *configHandoff) copyMark(ctx context.Context) (string, error) {
	mark, err := h.mark(ctx)
	if err != nil {
		return "", err
	}
	history, err := h.store.HistoryMark(ctx)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	io.WriteString(&b, mark+"\n"+history+"\n")
	if h.pool != nil {
		if st, ok := h.pool.readStatus(); ok && st.State == "done" {
			b.WriteString(st.At.UTC().Format(time.RFC3339Nano))
		}
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:]), nil
}

// copyDue decides the next request. While computers wait for their release
// the copies only get listed: a new one would push out those of the device
// that is gone.
func (h *configHandoff) copyDue(ctx context.Context, waiting bool, now time.Time) (action, mark string, err error) {
	st, known := h.copies()
	if asked := h.copied; asked.Action != "" && (!known || !st.Asked.Equal(asked.At)) && now.Sub(asked.At) < configWork && !now.Before(asked.At) {
		return "", "", nil
	}
	since := now.Sub(st.At)
	if known && since < 0 {
		since = configCopyDaily
	}
	unreached := st.PoolReason == "disk" || st.PoolReason == "full" || st.PoolReason == "unreachable"
	if waiting {
		if !known || st.Action != configbackup.ActionList || (st.State == configbackup.Failed || unreached) && since >= configCopyRetry {
			return configbackup.ActionList, "", nil
		}
		return "", "", nil
	}
	if mark, err = h.copyMark(ctx); err != nil {
		return "", "", err
	}
	var last configRecord
	made := h.read(configCopyFile, &last)
	age := now.Sub(last.At)
	failed := known && st.Asked.Equal(last.At) && st.State == configbackup.Failed
	if !made || age < 0 || age >= configCopyDaily || (mark != last.Mark || failed) && age >= configCopyPause {
		return configbackup.ActionMake, mark, nil
	}
	if known && st.State == configbackup.Done && unreached && since >= configCopyRetry {
		return configbackup.ActionPush, "", nil
	}
	return "", "", nil
}

func (h *configHandoff) copyAsk(ctx context.Context, action, mark string, keepOut bool, now time.Time) error {
	if action == configbackup.ActionMake {
		if free, err := h.free(h.dir); err != nil || free < configReserve {
			return errConfigSpace
		}
		snapshot := h.at(configbackup.CopySnapshot)
		if err := os.RemoveAll(snapshot); err != nil {
			return err
		}
		if err := h.store.Backup(ctx, snapshot); err != nil {
			return err
		}
		if err := spool.Write(h.at(configCopyFile), configRecord{now, mark}, 0o600); err != nil {
			return err
		}
	}
	req := configbackup.CopyRequest{Action: action, At: now, KeepOut: keepOut}
	if err := spool.Write(filepath.Join(h.spool, configbackup.CopyRequestFile), req, 0o600); err != nil {
		return err
	}
	h.copied = req
	return nil
}

func (b *browserUI) copyConfig(ctx context.Context, now time.Time) error {
	h := b.config
	if h.restoreLook(now).State == configbackup.Working || b.updates.trial() {
		return nil
	}
	action, mark, err := h.copyDue(ctx, b.restored.closed(), now)
	if err != nil || action == "" {
		return err
	}
	return h.copyAsk(ctx, action, mark, b.poolNearlyFull(ctx, now), now)
}

// poolNearlyFull uses the mark of the last storage warning.
func (b *browserUI) poolNearlyFull(ctx context.Context, now time.Time) bool {
	obs, err := b.storage(ctx)
	if err != nil || now.Sub(obs.ObservedAt) > storageObservationLifetime {
		return false
	}
	free, usable, ok := obs.capacity()
	return ok && usable > 0 && float64(free) < float64(usable)*0.05
}

func (b *browserUI) watchCopies(ctx context.Context, every time.Duration, log func(string)) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	said := ""
	for {
		text := ""
		if err := b.copyConfig(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
			text = "configuration not copied: " + err.Error()
		}
		if text != "" && text != said {
			log(text)
		}
		said = text
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func newestCopy(copies []configbackup.Copy) (at time.Time) {
	for _, c := range copies {
		if t, ok := configbackup.CopyTime(c.Name); ok && t.After(at) {
			at = t
		}
	}
	return at
}

func (b *browserUI) configCopiesView(v *browserView) {
	st, known := b.config.copies()
	if !known {
		return
	}
	view := &browserConfigCopies{Last: v.Text("noch keine"), Local: v.Number(len(st.Local)), Pool: v.Number(len(st.Pool))}
	v.Config.Copies = view
	pool := map[string]bool{}
	all := slices.Clone(st.Local)
	for _, c := range st.Local {
		pool[c.Name] = false
	}
	for _, c := range st.Pool {
		if _, here := pool[c.Name]; !here {
			all = append(all, c)
		}
		pool[c.Name] = true
	}
	slices.SortFunc(all, func(x, y configbackup.Copy) int { return strings.Compare(y.Name, x.Name) })
	if at := newestCopy(all); !at.IsZero() {
		view.Last = v.Date(at)
	}
	switch {
	case st.State == configbackup.Failed:
		view.Problem = configReason(st.Reason)
	case st.PoolReason == "disk":
		view.Problem = "Im Pool liegt noch keine Kopie, weil eine Platte fehlt."
	case st.PoolReason == "full":
		view.Problem = "Der Pool ist fast voll. Neue Kopien bleiben nur auf dem Gerät."
	case st.PoolReason == "unreachable":
		view.Problem = "Der Pool ist gerade nicht erreichbar."
	}
	if r := v.Config.Release; r != nil {
		if last := b.restored.last(); last != nil {
			if at := newestCopy(st.Pool); at.After(last.Created) {
				r.Newer = v.Date(at)
			}
		}
	}
	// Only when the page takes a file as well.
	if back := v.Config.Restore; back == nil || back.Offer != nil || back.Applying || back.Checking || back.Uploading {
		return
	}
	first := newestCopy(all)
	if r := v.Config.Release; r != nil && r.Newer != "" {
		// The newest one here is of the empty device before the restore.
		first = newestCopy(st.Pool)
	}
	for _, c := range all {
		at, _ := configbackup.CopyTime(c.Name)
		place := v.Text("Gerät")
		if pool[c.Name] {
			place = v.Text("Pool")
		}
		view.Choice = append(view.Choice, browserConfigCopy{Name: c.Name, Text: v.Date(at) + " · " + place + " · " + v.FileSize(uint64(max(c.Size, 0))), Chosen: at.Equal(first)})
	}
}

// configCopyCheck lets the helper open a stored copy like an uploaded file.
func (b *browserUI) configCopyCheck(r *http.Request, c state.VaultCaller, v browserView, now time.Time) (int, string) {
	h := b.config
	if h.keyDir == "" || !h.upload.TryLock() {
		return http.StatusConflict, "Dieser Schritt ist gerade nicht möglich."
	}
	defer h.upload.Unlock()
	if h.restoreLook(now).State == configbackup.Working {
		return http.StatusConflict, "Dieser Schritt ist gerade nicht möglich."
	}
	name := r.PostForm.Get("copy")
	st, _ := h.copies()
	if !slices.ContainsFunc(slices.Concat(st.Local, st.Pool), func(c configbackup.Copy) bool { return c.Name == name }) {
		return http.StatusBadRequest, "Diese Kopie gibt es nicht mehr."
	}
	key := strings.TrimSpace(r.PostForm.Get("key"))
	if key == "" {
		return http.StatusUnprocessableEntity, "Bitte den Schlüssel vom Papier eingeben."
	}
	if b.store.RequestSystemChange(r.Context(), c, state.SystemChange{Subject: "config-check"}) != nil {
		return http.StatusServiceUnavailable, systemNotRecorded
	}
	file := filepath.Join(h.keyDir, configbackup.KeyFile)
	if writeSecret(file, key) != nil || h.restoreRequest(configbackup.RestoreRequest{Action: configbackup.ActionCheck, Actor: v.Principal.ID, At: now, Copy: name}) != nil {
		_ = os.Remove(file)
		return http.StatusServiceUnavailable, "Anfrage konnte nicht abgelegt werden."
	}
	return http.StatusOK, ""
}

// configCopyPoint tells when the copies have stopped.
func (b *browserUI) configCopyPoint(v browserView, now time.Time) (browserOpenPoint, bool) {
	if b.config == nil || !v.CanManage || b.recovery || b.restored.closed() {
		return browserOpenPoint{}, false
	}
	st, known := b.config.copies()
	if !known {
		return browserOpenPoint{}, false
	}
	at, text := newestCopy(st.Pool), "Keine aktuelle Kopie der Konfiguration im Pool"
	if st.PoolReason == "none" {
		at, text = newestCopy(st.Local), "Keine aktuelle Kopie der Konfiguration"
	} else if at.IsZero() && len(st.Local) != 0 {
		// The first one gets the usual time.
		at, _ = configbackup.CopyTime(slices.MinFunc(st.Local, func(x, y configbackup.Copy) int { return strings.Compare(x.Name, y.Name) }).Name)
	}
	if at.IsZero() || now.Sub(at) < configCopyOld {
		return browserOpenPoint{}, false
	}
	return browserOpenPoint{State: "attention", Text: v.Text(text), Detail: v.Text("Letzte Kopie") + ": " + v.Date(at), Href: configPath}, true
}
