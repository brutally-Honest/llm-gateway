package ui

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/uncaptured"
)

// uncapturedJSON is /api/uncaptured: how many runs went around the gateway since a time
// (spec 051 AC21). Known is false when the gateway was started without the record's path
// (an install from before 051, or a gateway started by hand), so the page says nothing
// rather than show 0 as a fact (E14).
type uncapturedJSON struct {
	Known bool `json:"known"`
	Count int  `json:"count"`
}

func mountUncaptured(api chi.Router, d Deps) { api.Get("/uncaptured", d.getUncaptured) }

func (d Deps) getUncaptured(w http.ResponseWriter, r *http.Request) {
	since, err := time.Parse(time.RFC3339, r.URL.Query().Get("since"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "since must be an RFC 3339 time")
		return
	}
	if d.UncapturedRuns == "" {
		writeJSON(w, uncapturedJSON{})
		return
	}
	n, err := uncaptured.Count(d.UncapturedRuns, since)
	if err != nil {
		// the file is the user's; a read error is logged by path only and shown as unknown
		if d.Log != nil {
			d.Log.Warn("uncaptured runs unreadable", zap.String("path", d.UncapturedRuns))
		}
		writeJSON(w, uncapturedJSON{})
		return
	}
	writeJSON(w, uncapturedJSON{Known: true, Count: n})
}
