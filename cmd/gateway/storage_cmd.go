package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/observability"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// storageUsage is the one usage form of `gateway storage`.
const storageUsage = "storage [--json] [-config <path>]"

// runStorage is the split of Settings, Storage and the progress of making older calls smaller
// (spec 078). The progress is a running gateway's when it works on the same store, and else what
// the rows say. A store that is not upgraded yet still gives its sizes.
func runStorage(ctx context.Context, d deps) int {
	x, cfg, dir, code, done := parseRead(d, "storage", storageUsage, nil, func(x *readRun) string {
		if len(x.args) > 0 {
			return "unexpected argument " + x.args[0]
		}
		return ""
	})
	if done {
		return code
	}
	var usage store.DiskUsage
	progress := observability.Smaller{State: observability.SmallerUnknown}
	r, err := store.OpenReader(dir)
	switch {
	case errors.Is(err, store.ErrOldSchema):
		if usage, err = store.ReadDiskUsage(ctx, dir); err != nil {
			return x.failRead(err)
		}
	case err != nil:
		return x.failOpen(err)
	default:
		defer func() { _ = r.Close() }()
		c := r.WithContext(ctx)
		if usage, err = c.DiskUsage(); err != nil {
			return x.failRead(err)
		}
		converted, total, err := c.BodyCounts()
		if err != nil {
			return x.failRead(err)
		}
		var live *observability.Convert
		if _, h := askGateway(ctx, cfg.ListenAddr); h != nil && h.Convert != nil && h.Convert.Store == keepdays.PathID(dir) {
			live = h.Convert
		}
		progress = observability.SmallerFrom(live, converted, total)
	}
	out := ui.StorageOf(usage)
	out.Convert = &progress
	return x.write("llm-gateway.storage", out, func(w io.Writer) { printStorage(w, out) })
}

// printStorage is the page's Storage section as text: the total, its three parts and the
// progress.
func printStorage(w io.Writer, s ui.Storage) {
	_, _ = fmt.Fprintf(w, "%s used on disk\n", humanBytes(s.Total))
	for _, p := range []struct {
		name string
		n    int64
	}{
		{"Sessions, calls and events (database)", s.Database + s.WAL - s.Free},
		{fmt.Sprintf("Larger content, kept as files (%d)", s.BlobFiles), s.Blobs},
		{"Free space the database can reuse", s.Free},
	} {
		_, _ = fmt.Fprintf(w, "  %-42s %10s\n", p.name, humanBytes(p.n))
	}
	_, _ = fmt.Fprintf(w, "Older calls: %s\n", s.Convert.Words())
}
