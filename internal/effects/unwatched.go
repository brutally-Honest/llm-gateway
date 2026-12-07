package effects

import (
	"sort"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// A folder without git that has more files than effects.files.max_files, or whose
// checkpoint runs longer than effects.files.scan_budget, is "too big to watch" for the
// session (spec 052 AC18, AC19). The mark lives in the runner's memory only, not in the
// store (research D13): the session page and doctor read it from the running gateway.
// A restart forgets it, and the first checkpoint after finds the folder too big again.

// markUnwatched records root as too big to watch for the session, and logs it once. A new
// mark publishes a view update for the session right away (AC29): the marking checkpoint
// stores no effect, so nothing else would tell the session page.
func (r *Runner) markUnwatched(id store.SessionIdent, root string, why *tooBigError) {
	r.mu.Lock()
	m := r.unwatched[id]
	if m == nil {
		m = map[string]time.Time{}
		r.unwatched[id] = m
	}
	_, known := m[root]
	m[root] = r.now()
	r.mu.Unlock()
	if known {
		return
	}
	r.log.Warn("effects: folder too big to watch, its file changes are not tracked for this session",
		zap.String("root", root), zap.String("why", why.why))
	if r.onSaved != nil {
		r.onSaved(id.Principal, id.Client, id.Key)
	}
}

// isUnwatched reports whether root is marked for the session.
func (r *Runner) isUnwatched(id store.SessionIdent, root string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.unwatched[id][root]
	return ok
}

// Unwatched lists the session's folders that are too big to watch, sorted.
func (r *Runner) Unwatched(id store.SessionIdent) []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]string, 0, len(r.unwatched[id]))
	for root := range r.unwatched[id] {
		out = append(out, root)
	}
	sort.Strings(out)
	return out
}

// UnwatchedFolders is how many folders, across all sessions, are marked too big to watch.
func (r *Runner) UnwatchedFolders() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := 0
	for _, m := range r.unwatched {
		n += len(m)
	}
	return n
}

// forgetUnwatched drops marks older than cutoff; the hourly sweep calls it with the
// snapshot retention, after which a session starts over anyway.
func (r *Runner) forgetUnwatched(cutoff time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for id, m := range r.unwatched {
		for root, at := range m {
			if at.Before(cutoff) {
				delete(m, root)
			}
		}
		if len(m) == 0 {
			delete(r.unwatched, id)
		}
	}
}
