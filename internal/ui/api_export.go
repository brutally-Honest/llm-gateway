package ui

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/brutally-honest/llm-gateway/internal/export"
)

func mountExport(api chi.Router, d Deps) {
	api.Get("/sessions/{id}/export", d.getExport)
}

// getExport serves the session's export as a download (spec 060): GET only, options in the
// query (format=markdown|json, diffs=0|1), built by Export, the same path the CLI runs.
// Options are checked before the session is looked up, so a bad option is a 400 whatever
// the id.
func (d Deps) getExport(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	format, err := export.ParseFormat(q.Get("format"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "format must be markdown or json")
		return
	}
	var diffs bool
	switch q.Get("diffs") {
	case "", "0":
	case "1":
		diffs = true
	default:
		writeErr(w, http.StatusBadRequest, "bad_request", "diffs must be 0 or 1")
		return
	}
	ctx, cancel := storeCtx(r)
	defer cancel()
	f, err := exportAt(ctx, d.Reader, d.Rules, d.AttributionSkew, chi.URLParam(r, "id"), export.Options{Format: format, Diffs: diffs}, d.now())
	if errors.Is(err, ErrNoSession) {
		writeErr(w, http.StatusNotFound, "not_found", "no such session")
		return
	}
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.ContentType)
	h.Set("Content-Disposition", `attachment; filename="`+f.Name+`"`)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(f.Body)
}
