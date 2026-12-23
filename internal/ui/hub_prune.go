package ui

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/logging"
)

// pruneWatchEvery is how often the hub reads the store's prune generation (spec 061 AC18).
// A var so tests can shorten it.
var pruneWatchEvery = time.Second

// The prune watch. A cleanup, in this process or in `gateway prune` beside it, raises the
// store's prune generation in every transaction that deletes. The caches already key on it
// (store.Version.Gen, the unassigned memo), so nothing deleted is served from them; but a
// page that is open keeps what it shows, and the caches still hold deleted text in memory
// and answer "latest" reads with it. So when the generation moves, the hub drops its
// in-memory caches, which from then on refuse a build that started before the cleanup, and
// tells every open stream, which sends a "pruned" event and closes: the page reloads its
// data from scratch.

// NotePruned asks the hub to read the generation now, without waiting for the next tick:
// the server calls it after a cleanup in this process.
func (h *Hub) NotePruned() {
	select {
	case h.pruneKick <- struct{}{}:
	default:
	}
}

// watchPrunes reads the generation every pruneWatchEvery and on a kick until the hub
// closes. The first read is the baseline: a cleanup before the hub started is already in
// what every cache reads.
func (h *Hub) watchPrunes() {
	tick := time.NewTicker(pruneWatchEvery)
	defer tick.Stop()
	var (
		last   int64
		known  bool
		warned bool
	)
	check := func() {
		ctx, cancel := context.WithTimeout(h.ctx, storeTimeout)
		g, err := h.genRead(ctx)
		cancel()
		if err != nil {
			if !warned && h.ctx.Err() == nil {
				warned = true
				h.log.Warn("ui hub: prune generation not readable", zap.Error(err))
			}
			return
		}
		warned = false
		if known && g != last {
			h.log.Info("ui hub: the store was cleaned up; open pages reload", zap.Int64("generation", g))
			h.pruned(g)
		}
		last, known = g, true
	}
	check()
	for {
		select {
		case <-h.done:
			return
		case <-h.ctx.Done():
			return
		case <-tick.C:
			check()
		case <-h.pruneKick:
			check()
		}
	}
}

// pruned drops the in-memory caches and ends every stream with a "pruned" event.
func (h *Hub) pruned(gen int64) {
	if h.timelines != nil {
		h.timelines.purge(gen)
	}
	if h.digests != nil {
		h.digests.purge(gen)
	}
	if h.views != nil {
		h.views.purge(gen)
	}
	h.mu.Lock()
	for s := range h.subs {
		s.pruned.Store(gen)
	}
	h.mu.Unlock()
	h.dropAll()
}

// prunedEvent is the SSE event a stream sends before it closes after a cleanup.
func prunedEvent(gen int64) string {
	return fmt.Sprintf("event: pruned\ndata: {\"generation\":%d}\n\n", gen)
}

// startPruneWatch runs watchPrunes when the hub can read the store.
func (h *Hub) startPruneWatch() {
	if h.genRead == nil || !h.begin() {
		return
	}
	logging.Go(h.log, "ui_hub_prunes", func() error { defer h.end(); h.watchPrunes(); return nil })
}
