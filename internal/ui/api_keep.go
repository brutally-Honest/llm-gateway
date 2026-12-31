package ui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/configedit"
	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// The routes of how long data is kept (spec 075, ADR 0028): the number in use, the preview
// that says what a new one would delete and issues a one-time token, and the UI's second POST.

// keepForever is the word for no limit, in a query, a body and the command.
const keepForever = "forever"

// keepOffer is what a token of the keep-days preview was issued for.
type keepOffer struct {
	days    int    // 0 is forever
	rev     string // the config file's content the person decided on
	deletes bool   // the preview showed something that would go
}

func mountKeep(api chi.Router, d Deps) {
	if d.Pruner == nil || d.Keep == nil {
		return
	}
	api.Get("/keep-days", d.getKeep)
	api.Get("/keep-days/preview", d.getKeepPreview)
	api.Post("/keep-days", d.postKeep)
}

type keepJSON struct {
	Days     int    `json:"days"` // 0 is forever
	Source   string `json:"source"`
	File     string `json:"file"`
	Editable bool   `json:"editable"`
	// Code and Reason say why it cannot be changed here; Line and Under what to write by hand.
	Code        string  `json:"code,omitempty"`
	Reason      string  `json:"reason,omitempty"`
	Under       string  `json:"under"`
	Line        string  `json:"line"`
	Problem     string  `json:"problem,omitempty"`
	NextCleanup *string `json:"next_cleanup"` // null when nothing is deleted by itself
	Rev         string  `json:"rev"`
}

func keepView(st keepdays.State) keepJSON {
	k := keepJSON{Days: st.Days, Source: st.Source, File: st.File, Editable: st.Editable, Code: st.Code, Reason: st.Reason,
		Under: "capture:", Line: configedit.KeepDaysLine(30), Problem: st.Problem, Rev: st.Rev}
	if st.Days > 0 {
		k.Line = configedit.KeepDaysLine(st.Days)
	}
	if !st.Next.IsZero() {
		next := st.Next.UTC().Format(time.RFC3339)
		k.NextCleanup = &next
	}
	return k
}

func (d Deps) getKeep(w http.ResponseWriter, _ *http.Request) {
	noStore(w)
	writeJSON(w, keepView(d.Keep.State()))
}

// ParseKeep reads a number of days as a person or a request gives it: digits alone, from 1 to
// the most a cutoff can take, or "forever", which is 0.
func ParseKeep(v string) (days int, ok bool) {
	if v == keepForever {
		return 0, true
	}
	n, err := strconv.Atoi(v)
	if err != nil || strconv.Itoa(n) != v || n < 1 || n > store.MaxPruneDays {
		return 0, false
	}
	return n, true
}

// PlanDeletes says whether a plan has anything to delete, an unfinished cleanup included.
func PlanDeletes(p store.PrunePlan) bool {
	return p.Sessions+p.Exchanges+p.HookEvents+p.Effects > 0 || p.Interrupted
}

type keepPreviewJSON struct {
	previewJSON
	Forever bool `json:"forever"`
	Deletes bool `json:"deletes"`
}

const badKeepDays = "days must be a whole number from 1 to 36500, or forever"

// getKeepPreview says what a number would delete now and issues the token a save needs. rev is
// the content of the config file the page showed; another one is refused here already.
func (d Deps) getKeepPreview(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	days, ok := ParseKeep(r.URL.Query().Get("days"))
	if !ok {
		writeErr(w, http.StatusBadRequest, "bad_request", badKeepDays)
		return
	}
	st := d.Keep.State()
	if !st.Editable {
		writeErr(w, http.StatusConflict, st.Code, st.Reason)
		return
	}
	if st.Rev != r.URL.Query().Get("rev") {
		writeKeepErr(w, configedit.ErrChanged)
		return
	}
	out := keepPreviewJSON{Forever: days == 0, previewJSON: previewJSON{Days: days, Cutoff: "0"}}
	var cutoff int64
	if days > 0 {
		at, err := store.PruneCutoff(d.now(), days)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "bad_request", badKeepDays)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), prunePreviewTimeout)
		defer cancel()
		plan, err := d.Pruner.Plan(ctx, at)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		cutoff = at.UnixNano()
		out.previewJSON = planPreview(days, at, plan)
		out.Deletes = PlanDeletes(plan)
	}
	d.Pruner.ClearResult()
	tok, exp, err := d.prune.mintFor(pruneToken{cutoff: cutoff, keep: &keepOffer{days: days, rev: st.Rev, deletes: out.Deletes}}, d.now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	out.Token, out.ExpiresAt = tok, exp.UTC().Format(time.RFC3339)
	writeJSON(w, out)
}

type keepRequest struct {
	Days   string `json:"days"` // a whole number, or "forever"
	Cutoff string `json:"cutoff"`
	Token  string `json:"token"`
	// Delete is "Save and delete": the person saw what would go and said yes.
	Delete bool `json:"delete"`
}

type keepSavedJSON struct {
	Keep keepJSON `json:"keep"`
	// Cleanup is the status of the cleanup this save started; null when it started none.
	Cleanup *PruneStatus `json:"cleanup"`
}

// postKeep saves the number, and with "Save and delete" starts the cleanup the preview showed.
// The checks are postPrune's; the token is also bound to the number and to the content of the
// config file. The cleanup is reserved, then the number is saved, then the cleanup starts: when
// one is running nothing is saved, and when saving fails nothing is deleted (D11).
func (d Deps) postKeep(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var req keepRequest
	if !readWrite(w, r, &req) {
		return
	}
	days, ok := ParseKeep(req.Days)
	if !ok || req.Token == "" || req.Cutoff == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "the body must be JSON with days, cutoff and token")
		return
	}
	cutoff, err := strconv.ParseInt(req.Cutoff, 10, 64)
	// The token is burnt whatever the answer, another number or cutoff included.
	offer, ok := d.prune.takeKeep(req.Token, days, cutoff, d.now())
	if !ok || err != nil {
		writeErr(w, http.StatusForbidden, "bad_token", "the preview has expired or was already used; try again")
		return
	}
	if offer.deletes && !req.Delete {
		writeErr(w, http.StatusConflict, "confirmation_required", "this number deletes data now; confirm what the preview showed")
		return
	}
	var held *Reservation
	if offer.deletes {
		if held, err = d.Pruner.Reserve(SourcePage); err != nil {
			writeErr(w, http.StatusConflict, "prune_running", "a cleanup is already running; nothing was saved")
			return
		}
	}
	if err := d.Keep.Save(days, offer.rev); err != nil {
		if held != nil {
			held.Release()
		}
		if d.Log != nil {
			d.Log.Warn("capture.keep_days not saved", zap.Error(err))
		}
		writeKeepErr(w, err)
		return
	}
	out, status := keepSavedJSON{}, http.StatusOK
	if held != nil {
		held.Start(d.Ctx, time.Unix(0, cutoff), pruneRunTimeout, d.prune.forgetUsage)
		st := d.Pruner.Status()
		out.Cleanup, status = &st, http.StatusAccepted
	}
	out.Keep = keepView(d.Keep.State())
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
}

// KeepErrorCode is the stable code of a save that wrote nothing.
func KeepErrorCode(err error) string {
	var u *configedit.UnsafeError
	switch {
	case errors.Is(err, configedit.ErrChanged):
		return "config_changed"
	case errors.Is(err, configedit.ErrBusy):
		return "config_busy"
	case errors.Is(err, keepdays.ErrEnv):
		return keepdays.CodeEnv
	case errors.Is(err, keepdays.ErrNoFile):
		return keepdays.CodeNoFile
	case errors.As(err, &u):
		return keepdays.CodeUnsafe
	}
	return "save_failed"
}

func writeKeepErr(w http.ResponseWriter, err error) {
	code, status := KeepErrorCode(err), http.StatusConflict
	if code == "save_failed" {
		status = http.StatusInternalServerError
	}
	writeErr(w, status, code, err.Error()+"; nothing was saved and nothing was deleted")
}
