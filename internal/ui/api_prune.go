package ui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/brutally-honest/llm-gateway/internal/observability"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Cleanup routes (spec 061, ADR 0028): the disk-usage line, the preview that issues a
// one-time token, and the one POST route of the UI.
const (
	// pruneTokenTTL is how long a preview's token can be used.
	pruneTokenTTL = 10 * time.Minute
	// pruneTokenMax is the most live tokens; a new preview past it drops the oldest.
	pruneTokenMax = 32
	// pruneBodyMax caps the POST body.
	pruneBodyMax = 4 << 10
	// prunePreviewTimeout bounds a preview. It counts what a cleanup would free, so on a
	// store of many thousand calls it can take longer than storeTimeout, which suits a page
	// read; the page says "Looking…" until it answers (review item 4, D29).
	prunePreviewTimeout = 2 * time.Minute
	// pruneRunTimeout bounds one cleanup started from the page. It runs in the background
	// (review 2, item 1); on a store of many thousand long calls it takes minutes.
	pruneRunTimeout = 2 * time.Hour
	// storageTTL is how long the disk-usage answer is reused: it walks the blob folder.
	storageTTL = 10 * time.Second
)

type pruneToken struct {
	cutoff  int64      // unix nanoseconds, as the preview computed it
	keep    *keepOffer // set on a token of the keep-days preview, which only its own route takes
	expires time.Time
	seq     uint64
}

// pruneState is the cleanup routes' memory: the live tokens, the cleanup that runs from the
// page, and the memo of the disk-usage answer. newRouter sets it.
type pruneState struct {
	mu     sync.Mutex
	tokens map[string]pruneToken
	seq    uint64

	umu     sync.Mutex
	usage   store.DiskUsage
	usageAt time.Time
	usageOK bool
}

func newPruneState() *pruneState { return &pruneState{tokens: map[string]pruneToken{}} }

// mint issues a token for cutoff, dropping expired tokens and, past pruneTokenMax, the oldest.
func (p *pruneState) mint(cutoff int64, now time.Time) (string, time.Time, error) {
	return p.mintFor(pruneToken{cutoff: cutoff}, now)
}

func (p *pruneState) mintFor(t pruneToken, now time.Time) (string, time.Time, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", time.Time{}, err
	}
	tok := base64.RawURLEncoding.EncodeToString(raw[:])
	exp := now.Add(pruneTokenTTL)
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, v := range p.tokens {
		if !now.Before(v.expires) {
			delete(p.tokens, k)
		}
	}
	for len(p.tokens) >= pruneTokenMax {
		oldest, first := "", true
		var low uint64
		for k, v := range p.tokens {
			if first || v.seq < low {
				oldest, low, first = k, v.seq, false
			}
		}
		delete(p.tokens, oldest)
	}
	p.seq++
	t.expires, t.seq = exp, p.seq
	p.tokens[tok] = t
	return tok, exp, nil
}

// take removes tok and reports whether it was known, unexpired and issued for cutoff. The
// token is gone whatever the answer: a token is shown to the server once.
func (p *pruneState) take(tok string, cutoff int64, now time.Time) bool {
	t, ok := p.takeAny(tok, cutoff, now)
	return ok && t.keep == nil
}

// takeKeep is take for a token of the keep-days preview, which must be for days too.
func (p *pruneState) takeKeep(tok string, days int, cutoff int64, now time.Time) (keepOffer, bool) {
	t, ok := p.takeAny(tok, cutoff, now)
	if !ok || t.keep == nil || t.keep.days != days {
		return keepOffer{}, false
	}
	return *t.keep, true
}

func (p *pruneState) takeAny(tok string, cutoff int64, now time.Time) (pruneToken, bool) {
	p.mu.Lock()
	t, ok := p.tokens[tok]
	delete(p.tokens, tok)
	p.mu.Unlock()
	return t, ok && now.Before(t.expires) && t.cutoff == cutoff
}

func (p *pruneState) forgetUsage() {
	p.umu.Lock()
	p.usageOK = false
	p.umu.Unlock()
}

func mountPrune(api chi.Router, d Deps) {
	if d.prune == nil {
		d.prune = newPruneState()
	}
	if d.Reader != nil {
		api.Get("/storage", d.getStorage)
	}
	if d.Pruner != nil {
		api.Get("/prune/preview", d.getPrunePreview)
		api.Get("/prune/status", d.getPruneStatus)
		api.Post("/prune", d.postPrune)
	}
}

func noStore(w http.ResponseWriter) { w.Header().Set("Cache-Control", "no-store") }

// Storage is the disk usage as /api/storage and `gateway storage` give it.
type Storage struct {
	Database  int64 `json:"database"`
	WAL       int64 `json:"wal"`
	Blobs     int64 `json:"blobs"`
	BlobFiles int   `json:"blob_files"`
	Free      int64 `json:"free"`
	Total     int64 `json:"total"`
	// Convert is the progress of making older calls smaller (spec 078). The page gets it only
	// while a conversion runs; the command always.
	Convert *observability.Smaller `json:"convert,omitempty"`
}

// StorageOf is u as Storage, without progress.
func StorageOf(u store.DiskUsage) Storage {
	return Storage{Database: u.Database, WAL: u.WAL, Blobs: u.Blobs, BlobFiles: u.BlobFiles, Free: u.Free, Total: u.Total()}
}

func (d Deps) getStorage(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	st := d.prune
	st.umu.Lock()
	defer st.umu.Unlock()
	now := d.now()
	if !st.usageOK || now.Sub(st.usageAt) >= storageTTL || now.Before(st.usageAt) {
		ctx, cancel := storeCtx(r)
		defer cancel()
		u, err := d.Reader.WithContext(ctx).DiskUsage()
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		st.usage, st.usageAt, st.usageOK = u, now, true
	}
	out := StorageOf(st.usage)
	// From memory, so it is as new as the request, whatever the age of the sizes.
	if d.Pruner != nil && d.Pruner.Store != nil {
		if p := d.Pruner.Store.ConvertProgress(); p.Running {
			c := observability.SmallerFrom(&observability.Convert{Running: true, Done: p.Done, Total: p.Total, Waiting: p.Waiting}, 0, 0)
			out.Convert = &c
		}
	}
	writeJSON(w, out)
}

type previewJSON struct {
	Days        int    `json:"days"`
	Cutoff      string `json:"cutoff"` // unix nanoseconds as a string: a JS number cannot hold it
	CutoffTime  string `json:"cutoff_time"`
	Sessions    int    `json:"sessions"`
	Calls       int    `json:"calls"`
	HookEvents  int    `json:"hook_events"`
	Effects     int    `json:"effects"`
	BlobFiles   int    `json:"blob_files"`
	BlobBytes   int64  `json:"blob_bytes"`
	InlineBytes int64  `json:"inline_bytes"`
	Pending     int    `json:"pending"`
	Interrupted bool   `json:"interrupted"` // an earlier cleanup stopped before its end
	Unindexed   int    `json:"unindexed"`
	Token       string `json:"token"`
	ExpiresAt   string `json:"expires_at"`
}

func (d Deps) getPrunePreview(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	raw := r.URL.Query().Get("days")
	days, err := strconv.Atoi(raw)
	if err != nil || strconv.Itoa(days) != raw {
		writeErr(w, http.StatusBadRequest, "bad_request", "days must be a whole number from 1 to "+strconv.Itoa(store.MaxPruneDays))
		return
	}
	now := d.now()
	cutoff, err := store.PruneCutoff(now, days)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "days must be a whole number from 1 to "+strconv.Itoa(store.MaxPruneDays))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), prunePreviewTimeout)
	defer cancel()
	plan, err := d.Pruner.Plan(ctx, cutoff)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	// A new preview replaces the last run's result on every page (review 2, item 1).
	d.Pruner.ClearResult()
	// The token's life starts when the preview is shown, however long the plan took.
	tok, exp, err := d.prune.mint(cutoff.UnixNano(), d.now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	out := planPreview(days, cutoff, plan)
	out.Token, out.ExpiresAt = tok, exp.UTC().Format(time.RFC3339)
	writeJSON(w, out)
}

// planPreview is plan as a preview's answer, without a token.
func planPreview(days int, cutoff time.Time, plan store.PrunePlan) previewJSON {
	return previewJSON{
		Days: days, Cutoff: strconv.FormatInt(cutoff.UnixNano(), 10), CutoffTime: cutoff.UTC().Format(time.RFC3339),
		Sessions: plan.Sessions, Calls: plan.Exchanges, HookEvents: plan.HookEvents, Effects: plan.Effects,
		BlobFiles: plan.BlobFiles, BlobBytes: plan.BlobBytes, InlineBytes: plan.InlineBytes, Pending: plan.Pending, Interrupted: plan.Interrupted, Unindexed: plan.Unindexed,
	}
}

type pruneRequest struct {
	Cutoff string `json:"cutoff"`
	Token  string `json:"token"`
}

type pruneResultJSON struct {
	Sessions    int   `json:"sessions"`
	Calls       int   `json:"calls"`
	HookEvents  int   `json:"hook_events"`
	Effects     int   `json:"effects"`
	Snapshots   int   `json:"snapshots"`
	Contents    int   `json:"contents"`
	BlobFiles   int   `json:"blob_files"`
	BlobBytes   int64 `json:"blob_bytes"`
	InlineBytes int64 `json:"inline_bytes"`
	FreeBytes   int64 `json:"free_bytes"`
	DurationMS  int64 `json:"duration_ms"`
}

func resultJSON(res store.PruneResult) pruneResultJSON {
	return pruneResultJSON{
		Sessions: res.Sessions, Calls: res.Exchanges, HookEvents: res.HookEvents, Effects: res.Effects,
		Snapshots: res.Snapshots, Contents: res.Contents, BlobFiles: res.BlobFiles, BlobBytes: res.BlobBytes,
		InlineBytes: res.InlineBytes, FreeBytes: res.FreeBytes, DurationMS: res.Duration.Milliseconds(),
	}
}

// getPruneStatus is the cleanup this gateway is running, or the last one it ran until the
// next preview, whoever started it: the page or capture.keep_days (review 2, item 1).
func (d Deps) getPruneStatus(w http.ResponseWriter, _ *http.Request) {
	noStore(w)
	writeJSON(w, d.Pruner.Status())
}

// sameOrigin reports whether the request carries exactly one Origin header and it is the
// UI's own origin, http:// plus the Host the request came to (which hostCheck has already
// held to a UI host). A missing Origin, "null" and every other origin are refused.
func sameOrigin(r *http.Request) bool {
	vals := r.Header.Values("Origin")
	if len(vals) != 1 || vals[0] == "" {
		return false
	}
	want := "http://" + r.Host
	return len(vals[0]) == len(want) && subtle.ConstantTimeCompare([]byte(strings.ToLower(vals[0])), []byte(strings.ToLower(want))) == 1
}

// readWrite makes the checks every write route shares (ADR 0028) after the Host one, in this
// order: Origin, content type, a small JSON body, which it reads into req. When one fails it
// has answered and returns false.
func readWrite(w http.ResponseWriter, r *http.Request, req any) bool {
	if !sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "bad_origin", "origin not allowed")
		return false
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeErr(w, http.StatusBadRequest, "bad_content_type", "content type must be application/json")
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, pruneBodyMax)).Decode(req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "the body must be JSON")
		return false
	}
	return true
}

// postPrune is the UI's route that deletes by age (ADR 0028). Checks run in this order:
// Host (middleware), Origin, content type, body, then the token and its cutoff, then that no
// cleanup is running. Only when all hold does it start one, in the background, and answer
// 202; GET /api/prune/status follows it.
func (d Deps) postPrune(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	var req pruneRequest
	if !readWrite(w, r, &req) {
		return
	}
	if req.Token == "" || req.Cutoff == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "the body must be JSON with cutoff and token")
		return
	}
	cutoff, err := strconv.ParseInt(req.Cutoff, 10, 64)
	// take burns the token whatever the answer, a wrong cutoff included.
	if !d.prune.take(req.Token, cutoff, d.now()) || err != nil {
		writeErr(w, http.StatusForbidden, "bad_token", "the preview has expired or was already used; preview again")
		return
	}
	// Every check above passed: the cleanup starts in the background and the answer is at
	// once, 202 with the status the page then follows (review 2, item 1). It runs on the
	// server's context, so shutdown stops it between transactions.
	if err := d.Pruner.Start(d.Ctx, time.Unix(0, cutoff), pruneRunTimeout, d.prune.forgetUsage); err != nil {
		writeErr(w, http.StatusConflict, "prune_running", "a cleanup is already running")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(d.Pruner.Status())
}
