package ui

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/brutally-honest/llm-gateway/internal/export"
)

// exportTimeout bounds one export request. An export builds each session in full, without
// the page's memos, up to export.MaxSessions of them, so it gets longer than storeTimeout
// (research D20).
const exportTimeout = 30 * time.Second

func mountExport(api chi.Router, d Deps) {
	api.Get("/sessions/export", d.getExportMany)
	api.Get("/sessions/{id}/export", d.getExport)
}

// exportOptions reads format=markdown|json and diffs=0|1 (both optional) from the query;
// ok is false, and a 400 written, for any other value.
func exportOptions(w http.ResponseWriter, r *http.Request) (export.Options, bool) {
	q := r.URL.Query()
	format, err := export.ParseFormat(q.Get("format"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "format must be markdown or json")
		return export.Options{}, false
	}
	var diffs bool
	switch q.Get("diffs") {
	case "", "0":
	case "1":
		diffs = true
	default:
		writeErr(w, http.StatusBadRequest, "bad_request", "diffs must be 0 or 1")
		return export.Options{}, false
	}
	return export.Options{Format: format, Diffs: diffs}, true
}

// writeExport sends f as a download: attachment with its safe name, its content type,
// nosniff, and no-store (the file holds prompts and secrets as sent).
func writeExport(w http.ResponseWriter, f ExportFile) {
	h := w.Header()
	h.Set("Content-Type", f.ContentType)
	h.Set("Content-Disposition", `attachment; filename="`+f.Name+`"`)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(f.Body)
}

// getExport serves the session's export as a download (spec 060): GET only, options in the
// query (format=markdown|json, diffs=0|1), built by Export, the same path the CLI runs.
// Options are checked before the session is looked up, so a bad option is a 400 whatever
// the id.
func (d Deps) getExport(w http.ResponseWriter, r *http.Request) {
	opts, ok := exportOptions(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), exportTimeout)
	defer cancel()
	f, err := exportAt(ctx, d.Reader, d.Rules, d.AttributionSkew, chi.URLParam(r, "id"), opts, d.now())
	if errors.Is(err, ErrNoSession) {
		writeErr(w, http.StatusNotFound, "not_found", "no such session")
		return
	}
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeExport(w, f)
}

// getExportMany serves several sessions as one download (spec 060 AC21):
// ?id=<id>&id=<id>… with 1 to export.MaxSessions distinct ids, in the order given, and the
// same options as one session. Options and the id count are checked before the store is
// read; an unknown session is a 404 that says which one, by place.
func (d Deps) getExportMany(w http.ResponseWriter, r *http.Request) {
	opts, ok := exportOptions(w, r)
	if !ok {
		return
	}
	ids := DistinctIDs(r.URL.Query()["id"])
	if len(ids) == 0 || len(ids) > export.MaxSessions {
		writeErr(w, http.StatusBadRequest, "bad_request", "give 1 to 20 session ids as id=")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), exportTimeout)
	defer cancel()
	f, err := exportManyAt(ctx, d.Reader, d.Rules, d.AttributionSkew, ids, opts, d.now())
	var none NoSessionError
	if errors.As(err, &none) {
		writeErr(w, http.StatusNotFound, "not_found", none.Error()[len("ui: "):])
		return
	}
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeExport(w, f)
}
