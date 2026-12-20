package ui

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Pruner runs cleanups by age (spec 061) for the UI route, the schedule and the CLI: the
// store's cleanup, then the view-cache entries of what it deleted. The view cache holds
// session text, so it is cleaned with the store.
type Pruner struct {
	Store *store.Store
	// Dir is capture.dir, where the store and view-cache/ live.
	Dir string
	Log *zap.Logger
	// Ran, when set, is called after every run that deleted something, with no lock held:
	// the server points it at the hub, so open pages reload without waiting for the
	// generation poll.
	Ran func()
}

// Plan is the store's plan at cutoff.
func (p *Pruner) Plan(ctx context.Context, cutoff time.Time) (store.PrunePlan, error) {
	return p.Store.PlanPrune(ctx, cutoff)
}

// Run deletes everything older than cutoff, then the view-cache entries of every session it
// deleted (after each transaction, in every build folder), then every view-cache entry
// whose session the store no longer holds, which also finishes after a run that stopped
// between a commit and its removals. A failure to clean the view cache is logged and does
// not fail the run: the entries are keyed on the store's prune generation and can no longer
// be served.
func (p *Pruner) Run(ctx context.Context, cutoff time.Time) (store.PruneResult, error) {
	log := p.Log
	if log == nil {
		log = zap.NewNop()
	}
	res, err := p.Store.Prune(ctx, cutoff, store.PruneOptions{Deleted: func(ids []store.SessionIdent) {
		RemoveViewCacheEntries(p.Dir, ids)
	}})
	if err != nil {
		return res, err
	}
	if n, serr := SweepViewCache(ctx, p.Dir); serr != nil {
		log.Warn("cleanup: view cache not swept", zap.Error(serr))
	} else if n > 0 {
		log.Info("cleanup: removed view-cache entries of sessions no longer stored", zap.Int("entries", n))
	}
	if p.Ran != nil && res.Sessions+res.Exchanges+res.HookEvents+res.Effects > 0 {
		p.Ran()
	}
	return res, nil
}

// buildDirs lists the build folders under dir/view-cache.
func buildDirs(dir string) []string {
	base := filepath.Join(dir, diskDirName)
	ents, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range ents {
		if e.IsDir() {
			out = append(out, filepath.Join(base, e.Name()))
		}
	}
	return out
}

// RemoveViewCacheEntries deletes the memo and view files of ids in every build folder
// under dir/view-cache. Missing files are fine.
func RemoveViewCacheEntries(dir string, ids []store.SessionIdent) {
	builds := buildDirs(dir)
	for _, id := range ids {
		name := fileName(id)
		for _, b := range builds {
			for _, kind := range []string{diskMemoDir, diskViewDir} {
				_ = os.Remove(filepath.Join(b, kind, name))
			}
		}
	}
}

// SweepViewCache deletes every memo and view file, in every build folder under
// dir/view-cache, whose session the store in dir no longer holds, and returns how many went.
// Temp files are left to the cache's own clean-up: a running gateway may be writing them. A
// missing store or view cache is nothing to sweep.
func SweepViewCache(ctx context.Context, dir string) (int, error) {
	builds := buildDirs(dir)
	if len(builds) == 0 {
		return 0, nil
	}
	r, err := store.OpenReader(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return 0, nil
		}
		return 0, err
	}
	defer func() { _ = r.Close() }()
	ids, err := r.WithContext(ctx).SessionIdents()
	if err != nil {
		return 0, err
	}
	live := make(map[string]bool, len(ids))
	for _, id := range ids {
		live[fileName(id)] = true
	}
	n := 0
	for _, b := range builds {
		for _, kind := range []string{diskMemoDir, diskViewDir} {
			ents, err := os.ReadDir(filepath.Join(b, kind))
			if err != nil {
				continue
			}
			for _, e := range ents {
				name := e.Name()
				if e.IsDir() || strings.HasPrefix(name, diskTmp) || live[name] {
					continue
				}
				if os.Remove(filepath.Join(b, kind, name)) == nil {
					n++
				}
			}
		}
	}
	return n, nil
}
