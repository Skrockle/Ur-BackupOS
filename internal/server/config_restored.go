package server

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ur-backupos/internal/identifiers"
	"ur-backupos/internal/spool"
	"ur-backupos/internal/state"
	"ur-backupos/internal/strictjson"
)

// RestoredConfig records that this state came out of a configuration backup.
// It lies beside the state. Until Released is set the server takes nothing
// from any computer: the old state does not know what was locked afterwards.
type RestoredConfig struct {
	At      time.Time `json:"at"`
	Created time.Time `json:"created"` // when the file was made
	Name    string    `json:"name"`
	Content string    `json:"content"` // SHA-256 of the file
	Actor   string    `json:"actor"`
	// Waiting restores name a target of the earlier system disk and never start.
	Waiting []string `json:"waiting"`
	// Blocked plans could not be taken over.
	Blocked    []string  `json:"blocked"`
	Released   time.Time `json:"released"`
	ReleasedBy string    `json:"released_by"`
}

func (r RestoredConfig) valid() bool {
	return identifiers.Valid(r.Actor) && len(r.Content) == 64 && strings.Trim(r.Content, "0123456789abcdef") == "" && len(r.Name) <= 253 && !r.At.IsZero() && !r.Created.IsZero()
}

func restoredConfigFile(cfg Config) string {
	return filepath.Join(filepath.Dir(cfg.StateDir), "restored.json")
}

const abandonedByRestore = "Konfiguration auf neuer Systemplatte zurückgespielt"

// FinishConfigRestore makes a state from a configuration backup usable on this
// system disk, before the server starts: the restore directories of every plan
// are made anew, open restores end, and the record above closes the door for
// the computers. A plan that fails stays blocked and does not hold up the rest;
// problems says why.
func FinishConfigRestore(ctx context.Context, cfg Config, record RestoredConfig) (problems []string, err error) {
	return finishConfigRestore(ctx, cfg, record, RebuildPlanRestore)
}

func finishConfigRestore(ctx context.Context, cfg Config, record RestoredConfig, rebuild func(context.Context, Config, string) (RebuiltPlan, error)) (problems []string, err error) {
	if !record.valid() || cfg.StateDir == "" || cfg.AgentPlans == nil {
		return nil, errors.New("invalid restore of the configuration")
	}
	c := *cfg.AgentPlans
	// Empty directories are not part of the file.
	for _, dir := range []string{c.Directory, c.RuntimeDirectory, c.completion(), filepath.Join(c.completion(), "tmp"), filepath.Join(c.RuntimeDirectory, "tools")} {
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			return nil, errors.New("plan directory not created")
		}
	}
	record.Waiting, record.Blocked = []string{}, []string{}
	records, blocked := readAgentPlans(c)
	for _, b := range blocked {
		if b.ID != "" {
			record.Blocked = append(record.Blocked, b.ID)
		}
	}
	for _, r := range records {
		plan, err := rebuild(ctx, cfg, r.PolicyID)
		for _, open := range plan.Open {
			if err == nil {
				_, err = AbandonRestore(ctx, cfg, open.JobID, open.ExecutionID, abandonedByRestore)
			}
		}
		record.Waiting = append(record.Waiting, plan.Waiting...)
		if err != nil {
			record.Blocked = append(record.Blocked, r.PolicyID)
			problems = append(problems, r.PolicyID+": "+err.Error())
		}
	}
	// The record comes first: without it the computers would be let in.
	if err := spool.Write(restoredConfigFile(cfg), record, 0o600); err != nil {
		return problems, err
	}
	store, err := state.Open(ctx, cfg.StateDir)
	if err != nil {
		return problems, err
	}
	// The first new entry names the state that everything after it builds on.
	detail := record.Created.Format("20060102-150405") + "-" + record.Content[:32]
	err = store.CompleteSystemChange(ctx, record.Actor, state.SystemChange{Subject: "config-restored", Detail: detail}, true, record.At)
	return problems, errors.Join(err, store.Close())
}

// restoredGate holds the record while the server runs.
type restoredGate struct {
	path  string
	store *state.Store

	mu      sync.Mutex
	record  *RestoredConfig
	damaged bool
}

func openRestoredGate(cfg Config, store *state.Store) *restoredGate {
	g := &restoredGate{path: restoredConfigFile(cfg), store: store}
	data, err := spool.Read(g.path, 1<<20)
	if errors.Is(err, fs.ErrNotExist) {
		return g
	}
	var r RestoredConfig
	if err != nil || strictjson.Decode(data, &r) != nil || !r.valid() {
		g.damaged = true // closed: nobody can say that it was released
	} else {
		g.record = &r
	}
	store.BlockIntake(g.closed())
	return g
}

func (g *restoredGate) closed() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.damaged || g.record != nil && g.record.Released.IsZero()
}

// last returns a copy of the record, or nil.
func (g *restoredGate) last() *RestoredConfig {
	if g == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.record == nil {
		return nil
	}
	r := *g.record
	return &r
}

func (g *restoredGate) release(actor string, now time.Time) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	r := RestoredConfig{At: now, Created: now, Actor: actor, Content: strings.Repeat("0", 64), Waiting: []string{}, Blocked: []string{}}
	switch {
	case g.record != nil && g.record.Released.IsZero():
		r = *g.record
	case !g.damaged:
		return errors.New("nothing to release")
	}
	r.Released, r.ReleasedBy = now, actor
	if err := spool.Write(g.path, r, 0o600); err != nil {
		return err
	}
	g.record, g.damaged = &r, false
	g.store.BlockIntake(false)
	return nil
}
