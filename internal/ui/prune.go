package ui

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/logging"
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
	// Now is the clock for the status's times; nil is time.Now.
	Now func() time.Time

	// mu guards st, the status the page reads (review 2, item 1). One run at a time: a
	// second Run or Start while st is running gets store.ErrPruneRunning.
	mu sync.Mutex
	st PruneStatus
	// bg counts the runs Start began, for Wait.
	bg sync.WaitGroup
	// onProgress, when set (tests only), runs after each progress report is recorded, on
	// the cleanup's goroutine.
	onProgress func(store.PruneProgress)
}

// The states of PruneStatus.
const (
	PruneIdle    = "idle"
	PruneRunning = "running"
	PruneDone    = "done"
	PruneFailed  = "failed"
)

// Who started a run.
const (
	SourcePage     = "page"
	SourceSchedule = "schedule" // capture.keep_days
	SourceCLI      = "cli"
)

// PruneStatus is the last cleanup this gateway ran, or the one it is running. A done or
// failed run stays until the next preview (ClearResult) or the next run.
type PruneStatus struct {
	State  string `json:"state"`
	Source string `json:"source,omitempty"`
	// Phase, while running: one of store's Phase constants.
	Phase         string           `json:"phase,omitempty"`
	SessionsDone  int              `json:"sessions_done"`
	SessionsTotal int              `json:"sessions_total"`
	StartedAt     string           `json:"started_at,omitempty"`
	FinishedAt    string           `json:"finished_at,omitempty"`
	Result        *pruneResultJSON `json:"result,omitempty"`
	Error         *PruneError      `json:"error,omitempty"`
}

// PruneError is a failed run's code and message, the same the cleanup route answered with
// before it ran in the background.
type PruneError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// pruneFailure is the code and message for a run that ended with err.
func pruneFailure(err error) PruneError {
	switch {
	case errors.Is(err, store.ErrOlderWriter):
		return PruneError{"older_writer", "an older gateway is still writing to this store; restart the gateway with this version, then try again"}
	case errors.Is(err, store.ErrPruneRunning):
		return PruneError{"prune_running", "a cleanup is already running"}
	}
	return PruneError{"prune_failed", "the cleanup stopped before it finished; no session is half deleted; run it again"}
}

func (p *Pruner) now() time.Time {
	if p.Now != nil {
		return p.Now()
	}
	return time.Now()
}

// Status is a copy of the current status.
func (p *Pruner) Status() PruneStatus {
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.st
	if st.State == "" {
		st.State = PruneIdle
	}
	if st.Result != nil {
		r := *st.Result
		st.Result = &r
	}
	if st.Error != nil {
		e := *st.Error
		st.Error = &e
	}
	return st
}

// ClearResult forgets a done or failed run, so the status reads idle; a running one stays.
func (p *Pruner) ClearResult() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.st.State == PruneDone || p.st.State == PruneFailed {
		p.st = PruneStatus{State: PruneIdle}
	}
}

// begin reserves the one run for source and returns the status it replaces; false if one
// is running.
func (p *Pruner) begin(source string) (before PruneStatus, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.st.State == PruneRunning {
		return PruneStatus{}, false
	}
	before = p.st
	p.st = PruneStatus{State: PruneRunning, Source: source, Phase: store.PhasePrepare,
		StartedAt: p.now().UTC().Format(time.RFC3339)}
	return before, true
}

// progress records where the running cleanup is. The loose and free phases have no
// sessions of their own, so the delete phase's counts stay on show.
func (p *Pruner) progress(pr store.PruneProgress) {
	p.mu.Lock()
	if p.st.State == PruneRunning {
		p.st.Phase = pr.Phase
		if pr.Phase != store.PhaseLoose && pr.Phase != store.PhaseFree {
			p.st.SessionsDone, p.st.SessionsTotal = pr.SessionsDone, pr.SessionsTotal
		}
	}
	p.mu.Unlock()
	if p.onProgress != nil {
		p.onProgress(pr)
	}
}

// end records how the run ended.
func (p *Pruner) end(res store.PruneResult, err error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.st.Phase = ""
	p.st.FinishedAt = p.now().UTC().Format(time.RFC3339)
	if err != nil {
		p.st.State = PruneFailed
		f := pruneFailure(err)
		p.st.Error = &f
		return
	}
	p.st.State = PruneDone
	r := resultJSON(res)
	p.st.Result = &r
}

// Start begins a cleanup of everything older than cutoff in the background and returns at
// once; store.ErrPruneRunning if one is running. The run is detached from the request that
// asked for it (a closed tab must not stop it halfway) but stops, between transactions,
// when base is cancelled: the server's shutdown. limit bounds it. after, when set, runs when
// it ends.
func (p *Pruner) Start(base context.Context, cutoff time.Time, limit time.Duration, after func()) error {
	r, err := p.Reserve(SourcePage)
	if err != nil {
		return err
	}
	r.Start(base, cutoff, limit, after)
	return nil
}

// Reservation is the one cleanup, held for a caller that has something to do before it
// starts (spec 075 D11). It must end with Start, Run or Release.
type Reservation struct {
	p      *Pruner
	before PruneStatus
}

// Reserve holds the one cleanup for source; store.ErrPruneRunning if one is running.
func (p *Pruner) Reserve(source string) (*Reservation, error) {
	before, ok := p.begin(source)
	if !ok {
		return nil, store.ErrPruneRunning
	}
	return &Reservation{p: p, before: before}, nil
}

// Release gives the reservation back: no cleanup ran, and the status is what it was.
func (r *Reservation) Release() {
	r.p.mu.Lock()
	r.p.st = r.before
	r.p.mu.Unlock()
}

// Run is Pruner.Run on the reservation.
func (r *Reservation) Run(ctx context.Context, cutoff time.Time) (store.PruneResult, error) {
	return r.p.run(ctx, cutoff)
}

// Start is Pruner.Start on the reservation.
func (r *Reservation) Start(base context.Context, cutoff time.Time, limit time.Duration, after func()) {
	p := r.p
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(base), limit)
	stop := context.AfterFunc(base, cancel)
	log := p.Log
	if log == nil {
		log = zap.NewNop()
	}
	p.bg.Add(1)
	logging.Go(log, "prune_page", func() error {
		defer p.bg.Done()
		defer cancel()
		defer stop()
		if _, err := p.run(ctx, cutoff); err != nil {
			log.Warn("cleanup from the page failed", zap.Error(err))
		}
		if after != nil {
			after()
		}
		return nil
	})
}

// Wait waits up to d for the runs Start began; it reports whether they ended.
func (p *Pruner) Wait(d time.Duration) bool {
	log := p.Log
	if log == nil {
		log = zap.NewNop()
	}
	done := logging.Go(log, "prune_wait", func() error { p.bg.Wait(); return nil })
	select {
	case <-done:
		return true
	case <-time.After(d):
		return false
	}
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
//
// source says who asks (SourceSchedule, SourceCLI); it shows in Status. A run while another
// is running gets store.ErrPruneRunning and leaves the status alone.
func (p *Pruner) Run(ctx context.Context, cutoff time.Time, source string) (store.PruneResult, error) {
	if _, ok := p.begin(source); !ok {
		return store.PruneResult{Cutoff: cutoff}, store.ErrPruneRunning
	}
	return p.run(ctx, cutoff)
}

// run is a reserved run: it records its progress and its end in the status.
func (p *Pruner) run(ctx context.Context, cutoff time.Time) (res store.PruneResult, err error) {
	defer func() { p.end(res, err) }()
	log := p.Log
	if log == nil {
		log = zap.NewNop()
	}
	res, err = p.Store.Prune(ctx, cutoff, store.PruneOptions{
		Deleted: func(ids []store.SessionIdent) {
			RemoveViewCacheEntries(p.Dir, ids)
		},
		Progress: p.progress,
	})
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
