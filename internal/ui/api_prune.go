package ui

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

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
	// pruneRunTimeout bounds one cleanup started from the page.
	pruneRunTimeout = 30 * time.Minute
	// storageTTL is how long the disk-usage answer is reused: it walks the blob folder.
	storageTTL = 10 * time.Second
)

type pruneToken struct {
	cutoff  int64 // unix nanoseconds, as the preview computed it
	expires time.Time
	seq     uint64
}

// pruneState is the cleanup routes' memory: the live tokens, the cleanup that runs from the
// page, and the memo of the disk-usage answer. newRouter sets it.
type pruneState struct {
	mu     sync.Mutex
	tokens map[string]pruneToken
	seq    uint64

	running atomic.Bool

	umu     sync.Mutex
	usage   store.DiskUsage
	usageAt time.Time
	usageOK bool
}

func newPruneState() *pruneState { return &pruneState{tokens: map[string]pruneToken{}} }

// mint issues a token for cutoff, dropping expired tokens and, past pruneTokenMax, the oldest.
func (p *pruneState) mint(cutoff int64, now time.Time) (string, time.Time, error) {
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
	p.tokens[tok] = pruneToken{cutoff: cutoff, expires: exp, seq: p.seq}
	return tok, exp, nil
}

// take removes tok and reports whether it was known, unexpired and issued for cutoff. The
// token is gone whatever the answer: a token is shown to the server once.
func (p *pruneState) take(tok string, cutoff int64, now time.Time) bool {
	p.mu.Lock()
	t, ok := p.tokens[tok]
	delete(p.tokens, tok)
	p.mu.Unlock()
	return ok && now.Before(t.expires) && t.cutoff == cutoff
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
		api.Post("/prune", d.postPrune)
	}
}

func noStore(w http.ResponseWriter) { w.Header().Set("Cache-Control", "no-store") }

type storageJSON struct {
	Database  int64 `json:"database"`
	WAL       int64 `json:"wal"`
	Blobs     int64 `json:"blobs"`
	BlobFiles int   `json:"blob_files"`
	Free      int64 `json:"free"`
	Total     int64 `json:"total"`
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
	u := st.usage
	writeJSON(w, storageJSON{Database: u.Database, WAL: u.WAL, Blobs: u.Blobs, BlobFiles: u.BlobFiles, Free: u.Free, Total: u.Total()})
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
	// The token's life starts when the preview is shown, however long the plan took.
	tok, exp, err := d.prune.mint(cutoff.UnixNano(), d.now())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "internal", "internal error")
		return
	}
	writeJSON(w, previewJSON{
		Days: days, Cutoff: strconv.FormatInt(cutoff.UnixNano(), 10), CutoffTime: cutoff.UTC().Format(time.RFC3339),
		Sessions: plan.Sessions, Calls: plan.Exchanges, HookEvents: plan.HookEvents, Effects: plan.Effects,
		BlobFiles: plan.BlobFiles, BlobBytes: plan.BlobBytes, InlineBytes: plan.InlineBytes, Pending: plan.Pending, Interrupted: plan.Interrupted, Unindexed: plan.Unindexed,
		Token: tok, ExpiresAt: exp.UTC().Format(time.RFC3339),
	})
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

// postPrune is the UI's one route that changes data (ADR 0028). Checks run in this order:
// Host (middleware), Origin, content type, body, then the token and its cutoff. It deletes
// only when all hold.
func (d Deps) postPrune(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	if !sameOrigin(r) {
		writeErr(w, http.StatusForbidden, "bad_origin", "origin not allowed")
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeErr(w, http.StatusBadRequest, "bad_content_type", "content type must be application/json")
		return
	}
	var req pruneRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, pruneBodyMax))
	if err := dec.Decode(&req); err != nil || req.Token == "" || req.Cutoff == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "the body must be JSON with cutoff and token")
		return
	}
	cutoff, err := strconv.ParseInt(req.Cutoff, 10, 64)
	// take burns the token whatever the answer, a wrong cutoff included.
	if !d.prune.take(req.Token, cutoff, d.now()) || err != nil {
		writeErr(w, http.StatusForbidden, "bad_token", "the preview has expired or was already used; preview again")
		return
	}
	if !d.prune.running.CompareAndSwap(false, true) {
		writeErr(w, http.StatusConflict, "prune_running", "a cleanup is already running")
		return
	}
	defer d.prune.running.Store(false)
	defer d.prune.forgetUsage()

	// The run is detached from the request: a closed tab must not stop it halfway. Stopping
	// is safe (the next run finishes), but finishing is what the user confirmed.
	base := d.Ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(base), pruneRunTimeout)
	defer cancel()
	stop := context.AfterFunc(base, cancel) // the server's own shutdown does stop it
	defer stop()

	res, err := d.Pruner.Run(ctx, time.Unix(0, cutoff))
	if err != nil {
		if errors.Is(err, store.ErrOlderWriter) {
			writeErr(w, http.StatusConflict, "older_writer", "an older gateway is still writing to this store; restart the gateway with this version, then try again")
			return
		}
		if errors.Is(err, store.ErrPruneRunning) {
			writeErr(w, http.StatusConflict, "prune_running", "a cleanup is already running")
			return
		}
		d.logger().Warn("cleanup from the page failed", zap.Error(err))
		writeErr(w, http.StatusInternalServerError, "prune_failed", "the cleanup stopped before it finished; no session is half deleted; run it again")
		return
	}
	writeJSON(w, pruneResultJSON{
		Sessions: res.Sessions, Calls: res.Exchanges, HookEvents: res.HookEvents, Effects: res.Effects,
		Snapshots: res.Snapshots, Contents: res.Contents, BlobFiles: res.BlobFiles, BlobBytes: res.BlobBytes,
		InlineBytes: res.InlineBytes, FreeBytes: res.FreeBytes, DurationMS: res.Duration.Milliseconds(),
	})
}
