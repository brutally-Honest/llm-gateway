package install

import (
	"context"
	"errors"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/observability"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// smallerCheck is one line on making older calls smaller (spec 078). It informs and never warns
// or fails. found is false when there is no store that can be read: the Store check covers that.
func smallerCheck(e *Env, p Paths, cfg config.Config, cfgOK bool) (Result, bool) {
	dir := cfg.Capture.Dir
	if dir == "" {
		dir = p.DataDir
	}
	progress := observability.Smaller{State: observability.SmallerUnknown}
	r, err := store.OpenReader(dir)
	switch {
	case errors.Is(err, store.ErrOldSchema):
	case err != nil:
		return Result{}, false
	default:
		defer func() { _ = r.Close() }()
		done, total, err := r.WithContext(context.Background()).BodyCounts()
		if err != nil {
			return Result{}, false
		}
		var live *observability.Convert
		if cfgOK && e.Fetch != nil {
			if h, ok := readHealth(e, cfg); ok && h.Convert != nil && h.Convert.Store == keepdays.PathID(dir) {
				live = h.Convert
			}
		}
		progress = observability.SmallerFrom(live, done, total)
	}
	// The Store check's section of the install guide: this line is about the same store.
	return Result{ID: "older-calls", Name: "Older calls", Level: Pass, Detail: progress.Words(), Link: anchor("store")}, true
}
