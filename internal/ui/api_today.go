package ui

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/brutally-honest/llm-gateway/internal/cost"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// todayJSON is the totals since a time (AC4): sessions with any activity (a model call or
// a hook, 017 D30), model calls with side calls included, and since spec 017 AC3 the files
// the sessions changed (distinct per session) and the sites they connected to (distinct
// hosts).
type todayJSON struct {
	Sessions   int         `json:"sessions"`
	Calls      int         `json:"calls"`
	Changed    int         `json:"changed"`
	Sites      int         `json:"sites"`
	Input      counterJSON `json:"input"`
	Output     counterJSON `json:"output"`
	CacheWrite counterJSON `json:"cache_write"`
	CacheRead  counterJSON `json:"cache_read"`
	// Cost is the API-equivalent cost of the calls since the time (spec 020 AC8).
	Cost cost.TotalJSON `json:"cost"`
	// Hourly is the same totals per whole hour from since, for the sparklines (spec 027 C6b).
	// Left out when the client asked for bucket=day.
	Hourly *hourlyJSON `json:"hourly,omitempty"`
	// Daily is the same per local day, for a range of several days (spec 051); only with
	// bucket=day.
	Daily *dailyJSON `json:"daily,omitempty"`
}

// maxHourlyBuckets caps the hourly arrays whatever since a client sends.
const maxHourlyBuckets = 48

// hourlyJSON: bucket i covers [start + i h, start + (i+1) h); buckets run up to and
// including the hour holding now. Calls counts model calls (side calls included),
// Sessions distinct sessions with a call or a hook in the bucket. The peaks are the
// largest values, so a client scales bars without computing.
type hourlyJSON struct {
	Start        string `json:"start"`
	Calls        []int  `json:"calls"`
	Sessions     []int  `json:"sessions"`
	PeakCalls    int    `json:"peak_calls"`
	PeakSessions int    `json:"peak_sessions"`
}

// maxDailyBuckets caps the daily arrays whatever since a client sends.
const maxDailyBuckets = 366

// dailyJSON is hourlyJSON per local day: bucket i covers [Starts[i], Starts[i+1]), and each
// start is a local midnight in the gateway's zone, so a day across a daylight-saving change
// is 23 or 25 hours long. Buckets run up to and including the day holding now.
type dailyJSON struct {
	hourlyJSON
	Starts []string `json:"starts"`
}

func (d Deps) loc() *time.Location {
	if d.Loc != nil {
		return d.Loc
	}
	return time.Local
}

// nextMidnight is the first local midnight after t's day began.
func nextMidnight(t time.Time, loc *time.Location) time.Time {
	y, m, day := t.In(loc).Date()
	return time.Date(y, m, day+1, 0, 0, 0, 0, loc)
}

// dailyBuckets counts per local day from the day holding since. The store's hook query is
// per whole hour from since, so a hook goes to the day holding the start of its hour; that
// is exact unless a zone's midnight is not on the hour from since (a half-hour daylight-
// saving shift).
func (d Deps) dailyBuckets(c *store.CtxReader, since time.Time, exs []store.ExchangeStub) (dailyJSON, error) {
	loc := d.loc()
	var starts []time.Time
	var end time.Time // the midnight after the last bucket
	if now := d.now(); !now.Before(since) {
		y, m, day := since.In(loc).Date()
		for s := time.Date(y, m, day, 0, 0, 0, 0, loc); !s.After(now) && len(starts) < maxDailyBuckets; s = nextMidnight(s, loc) {
			starts = append(starts, s)
			end = nextMidnight(s, loc)
		}
	}
	n := len(starts)
	out := dailyJSON{Starts: make([]string, n)}
	out.Start = since.In(loc).Format(time.RFC3339)
	out.Calls, out.Sessions = make([]int, n), make([]int, n)
	if n == 0 {
		return out, nil
	}
	for i, s := range starts {
		out.Starts[i] = s.Format(time.RFC3339)
	}
	out.Start = out.Starts[0]
	// the day holding an instant: the last start not after it, or -1 outside the buckets
	dayOf := func(ns int64) int {
		if ns >= end.UnixNano() {
			return -1
		}
		return sort.Search(n, func(i int) bool { return starts[i].UnixNano() > ns }) - 1
	}
	sess := make([]map[[3]string]bool, n)
	for i := range sess {
		sess[i] = map[[3]string]bool{}
	}
	for _, ex := range exs {
		i := dayOf(ex.StartedAt)
		if i < 0 {
			continue
		}
		out.Calls[i]++
		if ex.SessionKey != "" {
			sess[i][[3]string{ex.PrincipalID, ex.Client, ex.SessionKey}] = true
		}
	}
	hours := int((end.Sub(since) + time.Hour - 1) / time.Hour)
	hooked, err := c.HookSessionsByHour(since.UnixNano(), hours)
	if err != nil {
		return out, err
	}
	for _, hb := range hooked {
		if i := dayOf(since.Add(time.Duration(hb.Bucket) * time.Hour).UnixNano()); i >= 0 {
			sess[i][[3]string{hb.Session.Principal, hb.Session.Client, hb.Session.Key}] = true
		}
	}
	for i := range n {
		out.Sessions[i] = len(sess[i])
		out.PeakCalls = max(out.PeakCalls, out.Calls[i])
		out.PeakSessions = max(out.PeakSessions, out.Sessions[i])
	}
	return out, nil
}

func (d Deps) hourlyBuckets(c *store.CtxReader, since time.Time, exs []store.ExchangeStub) (hourlyJSON, error) {
	n := 0
	if now := d.now(); !now.Before(since) {
		n = min(int(now.Sub(since)/time.Hour)+1, maxHourlyBuckets)
	}
	h := hourlyJSON{Start: since.Format(time.RFC3339), Calls: make([]int, n), Sessions: make([]int, n)}
	if n == 0 {
		return h, nil
	}
	sess := make([]map[[3]string]bool, n)
	for i := range sess {
		sess[i] = map[[3]string]bool{}
	}
	bucket := func(ns int64) (int, bool) {
		i := int((ns - since.UnixNano()) / int64(time.Hour))
		return i, ns >= since.UnixNano() && i < n
	}
	for _, ex := range exs {
		i, ok := bucket(ex.StartedAt)
		if !ok {
			continue
		}
		h.Calls[i]++
		if ex.SessionKey != "" {
			sess[i][[3]string{ex.PrincipalID, ex.Client, ex.SessionKey}] = true
		}
	}
	hooked, err := c.HookSessionsByHour(since.UnixNano(), n)
	if err != nil {
		return h, err
	}
	for _, hb := range hooked {
		if hb.Bucket >= 0 && hb.Bucket < n {
			sess[hb.Bucket][[3]string{hb.Session.Principal, hb.Session.Client, hb.Session.Key}] = true
		}
	}
	for i := range n {
		h.Sessions[i] = len(sess[i])
		h.PeakCalls = max(h.PeakCalls, h.Calls[i])
		h.PeakSessions = max(h.PeakSessions, h.Sessions[i])
	}
	return h, nil
}

// callMemoMax bounds the memoised calls; past it the memo starts over, which only costs
// one slow request.
const callMemoMax = 50000

// CallMemo remembers, per request id, what a parsed call contributes to the totals (nil:
// the exchange is not a model call). A parse lands once, in one transaction with its
// events, and the price tables are fixed, so a parsed call's contribution never changes
// and is read from the store once. It is keyed by the call, not by the time the totals
// start from, so a new day reuses every call it shares with the old one. Safe for
// concurrent use.
//
// It also remembers which calls a subagent sent (spec 070), read from the request headers,
// which never change. Only the cost by model asks, so the day's totals read no header.
type CallMemo struct {
	mu  sync.Mutex
	m   map[string]*timeline.CallUsage
	sub map[string]bool
	// fill holds one token while a request reads the calls the memo does not know, so two
	// requests for one range do not both read them.
	fill chan struct{}
}

// NewCallMemo returns an empty memo.
func NewCallMemo() *CallMemo {
	return &CallMemo{m: map[string]*timeline.CallUsage{}, sub: map[string]bool{}, fill: make(chan struct{}, 1)}
}

func (c *CallMemo) owner(id string) (sub, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	sub, known = c.sub[id]
	return sub, known
}

func (c *CallMemo) putOwner(id string, sub bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.sub) >= callMemoMax {
		c.sub = map[string]bool{}
	}
	c.sub[id] = sub
}

func (c *CallMemo) get(id string) (*timeline.CallUsage, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	u, ok := c.m[id]
	return u, ok
}

func (c *CallMemo) put(id string, u *timeline.CallUsage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.m) >= callMemoMax {
		c.m = map[string]*timeline.CallUsage{}
	}
	c.m[id] = u
}

// callsSince is the exchanges that started at or after since and, beside each, its usage as
// the session totals read it, from its request and usage events; nil for one that is not a
// model call. An unparsed exchange has no events yet and is not memoised.
func (d Deps) callsSince(ctx context.Context, c *store.CtxReader, since time.Time) ([]store.ExchangeStub, []*timeline.CallUsage, error) {
	exs, err := c.ExchangeStubsSince(since.UnixNano())
	if err != nil {
		return nil, nil, err
	}
	usages, err := d.callUsages(ctx, c, exs)
	return exs, usages, err
}

// callUsages is the usage of each of exs, for callsSince.
func (d Deps) callUsages(ctx context.Context, c *store.CtxReader, exs []store.ExchangeStub) ([]*timeline.CallUsage, error) {
	usages := make([]*timeline.CallUsage, len(exs))
	// unknown is the parsed exchanges the memo does not know, filling usages from it
	unknown := func() map[string]int {
		at := map[string]int{}
		for i, ex := range exs {
			if !ex.Parsed {
				continue
			}
			if u, ok := d.Calls.get(ex.RequestID); ok {
				usages[i] = u
			} else {
				at[ex.RequestID] = i
			}
		}
		return at
	}
	if len(unknown()) == 0 {
		return usages, nil
	}
	select {
	case d.Calls.fill <- struct{}{}:
		defer func() { <-d.Calls.fill }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	at := unknown() // what the request before this one has not read
	if len(at) == 0 {
		return usages, nil
	}
	err := eachSpan(exs, slices.Sorted(maps.Values(at)), func(from, to int64, read []int) error {
		evs, err := c.CallEventsBetween(from, to, func(id []byte) bool {
			_, ok := at[string(id)]
			return ok
		})
		if err != nil {
			return err
		}
		store.InParallel(len(read), func(n int) {
			i := read[n]
			s := exs[i]
			usages[i] = timeline.CallOf(store.ExchangeRow{Protocol: s.Protocol, StartedAt: s.StartedAt,
				TTFBNS: s.TTFBNS, Status: s.Status, Parse: s.Parse, GatewayError: s.GatewayError}, evs[s.RequestID])
			d.Calls.put(s.RequestID, usages[i])
		})
		return nil
	})
	if err != nil {
		return nil, err
	}
	return usages, nil
}

func mountToday(api chi.Router, d Deps) { api.Get("/today", d.getToday) }

func (d Deps) getToday(w http.ResponseWriter, r *http.Request) {
	since, err := ParseSince(r.URL.Query().Get("since"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "since must be "+err.Error())
		return
	}
	bucket := r.URL.Query().Get("bucket")
	if bucket != "" && bucket != "hour" && bucket != "day" {
		writeErr(w, http.StatusBadRequest, "bad_request", "bucket must be hour or day")
		return
	}
	ctx, cancel := storeCtx(r)
	defer cancel()
	c := d.Reader.WithContext(ctx)
	exs, usages, err := d.callsSince(ctx, c, since)
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	calls := make([]timeline.CallUsage, 0, len(exs))
	for _, u := range usages {
		if u != nil {
			calls = append(calls, *u)
		}
	}
	u := usageToJSON(timeline.Summary{Total: timeline.Summarize(calls).Total})
	seen := map[[3]string]bool{}
	for _, ex := range exs {
		if ex.SessionKey != "" {
			seen[[3]string{ex.PrincipalID, ex.Client, ex.SessionKey}] = true
		}
	}
	// 017 AC3 (D30): a session with only hooks since the time counts too.
	hooked, err := c.HookSessionsSince(since.UnixNano())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	for _, id := range hooked {
		seen[[3]string{id.Principal, id.Client, id.Key}] = true
	}
	changed, sites, err := c.EffectTotalsSince(since.UnixNano())
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	res := todayJSON{
		Sessions: len(seen), Calls: len(calls), Changed: changed, Sites: sites,
		Input: u.Input, Output: u.Output, CacheWrite: u.CacheWrite, CacheRead: u.CacheRead, Cost: u.Cost,
	}
	if bucket == "day" {
		daily, err := d.dailyBuckets(c, since, exs)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		res.Daily = &daily
	} else {
		hourly, err := d.hourlyBuckets(c, since, exs)
		if err != nil {
			writeStoreErr(w, err)
			return
		}
		res.Hourly = &hourly
	}
	writeJSON(w, res)
}

// A range's calls are read side by side in at most callSpans spans of time, each on its own
// connection, and a span holds at least spanCalls calls.
const (
	callSpans = 4
	spanCalls = 500
)

// eachSpan splits the calls exs[i], i in read, into spans of time and calls do for all of them
// at once: with the span, from to before to, and the calls of read in it. exs is in start order
// and read is sorted.
func eachSpan(exs []store.ExchangeStub, read []int, do func(from, to int64, read []int) error) error {
	size := max(spanCalls, len(read)/callSpans+1)
	var spans [][]int
	for len(read) > 0 {
		n := min(size, len(read))
		for n < len(read) && exs[read[n]].StartedAt == exs[read[n-1]].StartedAt {
			n++ // calls of one instant stay together
		}
		spans, read = append(spans, read[:n]), read[n:]
	}
	errs := make([]error, len(spans))
	var wg sync.WaitGroup
	for i, span := range spans {
		from, to := exs[span[0]].StartedAt, exs[span[len(span)-1]].StartedAt+1
		wg.Go(func() { errs[i] = do(from, to, span) })
	}
	wg.Wait()
	return errors.Join(errs...)
}
