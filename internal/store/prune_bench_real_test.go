package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// The realistic benchmark: Claude Code resends the whole conversation on every call, so a
// call's events and content hashes grow with the session. TestPrune_RealisticTimings builds
// sessions that do the same, through the real write path (core.Canonicalize, SaveExchange,
// SaveParse, SaveHook, SaveEffects), and measures step 7, the preview and the cleanup from
// this process and from another one while capture runs. It runs only when
// LLMGW_PRUNE_BENCH_REAL is "sizes" (50, 200, 500 and 1,000 calls, one old and one recent
// of each) or "10k" (10,000 calls in 66 sessions). Set TMPDIR to a folder on a big disk:
// the stores are gigabytes. research.md keeps the figures.

type sessionSpec struct {
	key   string
	calls int
	old   bool
}

func realSpecs(t *testing.T, set string) []sessionSpec {
	var out []sessionSpec
	switch set {
	case "sizes":
		for _, n := range []int{50, 200, 500, 1000} {
			out = append(out, sessionSpec{fmt.Sprintf("old-%04d", n), n, true},
				sessionSpec{fmt.Sprintf("new-%04d", n), n, false})
		}
	case "tiny": // a smoke run of the benchmark itself
		out = append(out, sessionSpec{"old-0030", 30, true}, sessionSpec{"new-0060", 60, false})
	case "10k":
		i := 0
		for _, g := range [][2]int{{1000, 2}, {500, 4}, {200, 20}, {50, 40}} {
			for range g[1] {
				out = append(out, sessionSpec{fmt.Sprintf("s%02d-%04d", i, g[0]), g[0], i%2 == 0})
				i++
			}
		}
	default:
		t.Fatalf("LLMGW_PRUNE_BENCH_REAL = %q, want sizes, 10k or tiny", set)
	}
	return out
}

// pool is made-up text; every piece cut from it gets a unique prefix.
var pool = func() string {
	r := rand.New(rand.NewPCG(7, 7))
	var b strings.Builder
	for b.Len() < 1<<20 {
		for range 2 + r.IntN(9) {
			b.WriteByte(byte('a' + r.IntN(26)))
		}
		b.WriteByte(' ')
	}
	return b.String()
}()

// shared holds the 3 system prompts (~15 KB) and 3 tool lists (~40 KB) every session uses.
var shared = func() (out struct{ systems, tools []json.RawMessage }) {
	r := rand.New(rand.NewPCG(11, 11))
	for i := range 3 {
		out.systems = append(out.systems, json.RawMessage(fmt.Sprintf(`[{"type":"text","text":"system %d %s"}]`, i, cut(r, 15000))))
		var tl []string
		for j := range 40 {
			tl = append(tl, fmt.Sprintf(`{"name":"tool_%d_%d","description":"%s","input_schema":{"type":"object"}}`, i, j, cut(r, 1000)))
		}
		out.tools = append(out.tools, json.RawMessage("["+strings.Join(tl, ",")+"]"))
	}
	return
}()

func cut(r *rand.Rand, n int) string {
	off := r.IntN(len(pool) - n)
	return pool[off : off+n]
}

// gmsg is one history message with the events it brings: the message and its tool events.
type gmsg struct {
	role   string
	blocks []core.Block
	tools  []core.Event
}

// session generates the calls of one session: the history only grows, and call i resends
// all of it.
type session struct {
	key        string
	r          *rand.Rand
	n          int
	sys, tools int
	hist       []gmsg
	histEvents [][]core.Event // per history message, as sent in a request
}

func newSession(key string, seed uint64) *session {
	r := rand.New(rand.NewPCG(seed, seed^0x9e3779b9))
	return &session{key: key, r: r, sys: r.IntN(3), tools: r.IntN(3)}
}

func (g *session) text(typ, field string, lo, hi int) json.RawMessage {
	g.n++
	return json.RawMessage(fmt.Sprintf(`{"type":%q,%q:"n%d %s"}`, typ, field, g.n, cut(g.r, lo+g.r.IntN(hi-lo))))
}

func (g *session) resultSize() int {
	if g.r.IntN(10) == 0 {
		return 5000 + g.r.IntN(15000)
	}
	return 200 + g.r.IntN(2800)
}

// assistant makes the model's next message: optional reasoning and text, 1 or 2 tool calls.
func (g *session) assistant() gmsg {
	m := gmsg{role: "assistant"}
	if g.r.IntN(2) == 0 {
		m.blocks = append(m.blocks, core.Block{Type: core.BlockReasoning, Content: g.text("thinking", "thinking", 50, 2000)})
	}
	if g.r.IntN(5) < 3 {
		m.blocks = append(m.blocks, core.Block{Type: core.BlockText, Content: g.text("text", "text", 50, 2000)})
	}
	for range 1 + g.r.IntN(2) {
		g.n++
		id := fmt.Sprintf("toolu_%s_%d", g.key, g.n)
		in := json.RawMessage(fmt.Sprintf(`{"command":"n%d %s"}`, g.n, cut(g.r, 50+g.r.IntN(450))))
		m.blocks = append(m.blocks, core.Block{Type: core.BlockToolCall, ToolCallID: id})
		m.tools = append(m.tools, core.Event{Kind: core.KindToolCall, ToolCall: &core.ToolCallEvent{
			ID: id, Name: "Bash", Input: in, ExecutedBy: core.ExecutedByClient,
			Raw: json.RawMessage(fmt.Sprintf(`{"type":"tool_use","id":%q,"name":"Bash","input":%s}`, id, in))}})
	}
	return m
}

// user makes the client's next message: a result for each open tool call, now and then a prompt.
func (g *session) user(open []core.Event) gmsg {
	m := gmsg{role: "user"}
	for _, e := range open {
		id := e.ToolCall.ID
		content := json.RawMessage(fmt.Sprintf(`[{"type":"text","text":"n%d %s"}]`, g.n, cut(g.r, g.resultSize())))
		g.n++
		m.blocks = append(m.blocks, core.Block{Type: core.BlockToolResult, ToolCallID: id})
		m.tools = append(m.tools, core.Event{Kind: core.KindToolResult, ToolResult: &core.ToolResultEvent{
			ToolCallID: id, Content: content, ExecutedBy: core.ExecutedByClient,
			Raw: json.RawMessage(fmt.Sprintf(`{"type":"tool_result","tool_use_id":%q,"content":%s}`, id, content))}})
	}
	if g.r.IntN(10) == 0 {
		m.blocks = append(m.blocks, core.Block{Type: core.BlockText, Content: g.text("text", "text", 50, 600)})
	}
	return m
}

// events lists the canonical events of the next call: the request, every history message
// with its tool events, the response message with its tool calls, and the usage.
func (g *session) events(m gmsg) []core.Event {
	if len(g.hist) == 0 { // the first call sends one prompt
		p := gmsg{role: "user", blocks: []core.Block{{Type: core.BlockText, Content: g.text("text", "text", 200, 600)}}}
		g.push(p)
	}
	maxTok := int64(32000)
	in, out, cr, cw := int64(len(g.hist)*400), int64(300), int64(len(g.hist)*350), int64(50)
	ev := []core.Event{{Kind: core.KindRequest, Request: &core.RequestEvent{Model: "claude-opus-5-5", Stream: true,
		MaxTokens: &maxTok, System: shared.systems[g.sys], Tools: shared.tools[g.tools], HasSystem: true, HasTools: true,
		CacheHints: true, ReasoningRequested: true, ToolNames: []string{"Bash", "Read", "Edit"}}}}
	for _, h := range g.histEvents {
		ev = append(ev, h...)
	}
	ev = append(ev, core.Event{Kind: core.KindMessage, Message: &core.MessageEvent{Index: -1, Role: m.role,
		Source: core.SourceResponse, StopReason: "tool_use", ResponseID: "msg_" + g.key, Model: "claude-opus-5-5", Blocks: m.blocks}})
	for _, e := range m.tools {
		c := *e.ToolCall
		c.Source = core.SourceResponse
		ev = append(ev, core.Event{Kind: core.KindToolCall, ToolCall: &c})
	}
	return append(ev, core.Event{Kind: core.KindUsage, Usage: &core.UsageEvent{InputTokens: &in,
		OutputTokens: &out, CacheReadTokens: &cr, CacheWriteTokens: &cw}})
}

// push adds a message to the history, with its events as a request sends them.
func (g *session) push(m gmsg) {
	idx := len(g.hist)
	g.hist = append(g.hist, m)
	evs := []core.Event{{Kind: core.KindMessage, Message: &core.MessageEvent{Index: idx, Role: m.role,
		Source: core.SourceRequestHistory, Blocks: m.blocks}}}
	for _, e := range m.tools {
		switch {
		case e.ToolCall != nil:
			c := *e.ToolCall
			c.Source = core.SourceRequestHistory
			evs = append(evs, core.Event{Kind: core.KindToolCall, ToolCall: &c})
		default:
			r := *e.ToolResult
			r.Source = core.SourceRequestHistory
			evs = append(evs, core.Event{Kind: core.KindToolResult, ToolResult: &r})
		}
	}
	g.histEvents = append(g.histEvents, evs)
}

// call is one captured call: the exchange and its parse.
type call struct {
	ex       *core.Exchange
	stored   []core.StoredEvent
	contents []core.Content
}

// next builds the next call of the session, starting at start, and moves its history on by
// the response and the client's reply.
func (g *session) next(id string, start time.Time) call {
	resp := g.assistant()
	evs := g.events(resp)
	stored, contents, err := core.Canonicalize(evs, nil)
	if err != nil {
		panic(err)
	}
	g.push(resp)
	g.push(g.user(resp.tools))
	req := []byte(fmt.Sprintf(`{"stand_in":%q,"pad":"%s"}`, id, cut(g.r, 8000)))
	ex := exchange(id, req, []byte(fmt.Sprintf(`{"response":%q,"pad":"%s"}`, id, cut(g.r, 1500))))
	ex.SessionKey, ex.Client = g.key, "client-a"
	ex.Start, ex.End = start, start.Add(20*time.Second)
	return call{ex, stored, contents}
}

// write saves a call as the pipeline does and returns how long the exchange and the parse took.
func (c call) write(s *store.Store) (time.Duration, error) {
	t0 := time.Now()
	if err := s.SaveExchange(context.Background(), c.ex); err != nil {
		return 0, err
	}
	err := s.SaveParse(context.Background(), c.ex.RequestID, c.ex.PrincipalID, core.ParseOK, c.stored, c.contents)
	return time.Since(t0), err
}

// buildReal writes the sessions: calls a minute apart ending at the session's last
// activity, a hook event after each call and 5 file effects.
func buildReal(t *testing.T, s *store.Store, specs []sessionSpec) (calls int) {
	ctx := context.Background()
	r := rand.New(rand.NewPCG(3, 3))
	for si, sp := range specs {
		end := pruneNow.Add(-time.Hour)
		if sp.old {
			end = daysAgo(40 + 50*r.Float64())
		}
		g := newSession(sp.key, uint64(si+1))
		for i := range sp.calls {
			at := end.Add(-time.Duration(sp.calls-1-i) * time.Minute)
			c := g.next(fmt.Sprintf("%s-%04d", sp.key, i), at)
			if _, err := c.write(s); err != nil {
				t.Fatal(err)
			}
			payload := fmt.Sprintf(`{"session":%q,"n":%d,"pad":"%s"}`, sp.key, i, cut(g.r, 300))
			ev := core.HarnessEvent{Phase: core.PhasePostTool, SessionKey: sp.key, ToolCallID: fmt.Sprintf("hk-%s-%d", sp.key, i),
				ToolName: "Bash", ToolInput: []byte(fmt.Sprintf(`{"command":"ls %d"}`, i)), SourceName: "bench"}
			if err := s.SaveHook(ctx, hookRec(payload, ev, at.Add(5*time.Second))); err != nil {
				t.Fatal(err)
			}
			if i%max(1, sp.calls/5) == 0 {
				cp := []byte(fmt.Sprintf("file %s %d %s", sp.key, i, cut(g.r, 2000)))
				e := core.Effect{Kind: core.EffectFileChange, At: at, Principal: core.PrincipalLocal, Client: "client-a",
					SessionKey: sp.key, Root: "/w", Path: "/w/a.txt", Change: core.FileModified, Size: int64(len(cp)),
					Mode: "git", AfterHash: store.ContentHash(cp)}
				if err := s.SaveEffects(ctx, []core.Effect{e}, [][]byte{cp}); err != nil {
					t.Fatal(err)
				}
			}
			calls++
		}
	}
	return calls
}

// stripStep returns the database to the schema before its last step: it drops what that
// step made, whatever it is, by comparing with a fresh database at the earlier version.
func stripStep(t *testing.T, dir string) {
	t.Helper()
	last := store.MigrationCountForTest()
	ref, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "ref.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ref.Close() }()
	ref.SetMaxOpenConns(1)
	for n := 1; n < last; n++ {
		if _, err := ref.Exec(store.MigrationForTest(n)); err != nil {
			t.Fatal(err)
		}
	}
	names := func(db *sql.DB) (m map[string]string) {
		m = map[string]string{}
		rows, err := db.Query(`SELECT name, type FROM sqlite_master WHERE name NOT LIKE 'sqlite_%'`)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var n, ty string
			_ = rows.Scan(&n, &ty)
			m[n] = ty
		}
		return m
	}
	keep := names(ref)
	db := rawDB(t, dir)
	db.SetMaxOpenConns(1)
	have := names(db)
	for _, ty := range []string{"table", "index"} { // tables first: they take their indexes along
		for n, got := range have {
			if _, ok := keep[n]; !ok && got == ty {
				if _, err := db.Exec(fmt.Sprintf("DROP %s IF EXISTS %q", strings.ToUpper(ty), n)); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for _, q := range []string{fmt.Sprintf("PRAGMA user_version = %d", last-1), "VACUUM", "PRAGMA wal_checkpoint(TRUNCATE)"} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
}

func fileSize(p string) int64 {
	fi, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return fi.Size()
}

// dbSize checkpoints the WAL and returns the size of gateway.db.
func dbSize(t *testing.T, dir string) int64 {
	t.Helper()
	if _, err := rawDB(t, dir).Exec(`PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		t.Fatal(err)
	}
	return fileSize(filepath.Join(dir, dbName))
}

func mib(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }

// captureLoad stores realistic calls into growing "live" sessions at about 200 a second
// until stopped, and keeps each call's write time.
type captureLoad struct {
	wg   sync.WaitGroup
	stop context.CancelFunc
	lat  []time.Duration
	err  error
	// prefix starts the session keys this load writes.
	prefix string
}

// loads numbers the capture loads, so each writes its own call ids.
var loads int

func startCapture(t *testing.T, s *store.Store) *captureLoad {
	ctx, stop := context.WithCancel(t.Context())
	loads++
	prefix := fmt.Sprintf("live%d", loads)
	c := &captureLoad{stop: stop, prefix: prefix}
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		next := time.Now()
		var g *session
		for i := 0; ctx.Err() == nil; i++ {
			if i%100 == 0 { // a live session grows for 100 calls, then another starts
				g = newSession(fmt.Sprintf("%s-%03d", prefix, i/100), uint64(1000*loads+i))
			}
			cl := g.next(fmt.Sprintf("%s-%04d", g.key, i%100), pruneNow)
			d, err := cl.write(s)
			if err != nil {
				c.err = err
				return
			}
			c.lat = append(c.lat, d)
			next = next.Add(5 * time.Millisecond) // about 200 calls a second
			time.Sleep(time.Until(next))
		}
	}()
	return c
}

func (c *captureLoad) finish(t *testing.T, dir, label string) {
	t.Helper()
	time.Sleep(100 * time.Millisecond)
	c.stop()
	c.wg.Wait()
	if c.err != nil {
		t.Errorf("%s: a capture write failed: %v", label, c.err)
	}
	lat := slices.Clone(c.lat)
	slices.Sort(lat)
	var p99, longest time.Duration
	if len(lat) > 0 {
		p99, longest = lat[len(lat)*99/100], lat[len(lat)-1]
	}
	stored := count(t, rawDB(t, dir), `SELECT COUNT(*) FROM exchanges WHERE session_key LIKE ?`, c.prefix+"-%")
	t.Logf("%s capture (about 200 calls a second): %d calls written, %d stored, p99 call+parse %s, longest %s",
		label, len(lat), stored, p99.Round(time.Microsecond), longest.Round(time.Microsecond))
	if stored != len(lat) {
		t.Errorf("%s: %d calls written, %d stored", label, len(lat), stored)
	}
}

func logPrune(t *testing.T, label string, res store.PruneResult) {
	t.Logf("%s cleanup: %d sessions, %d calls, %d content rows, %s, %d transactions, longest lock %s (%s)",
		label, res.Sessions, res.Exchanges, res.Contents, res.Duration.Round(time.Millisecond),
		res.Batches, res.LongestLock.Round(time.Microsecond), res.LongestStep)
}

func TestPrune_RealisticTimings(t *testing.T) {
	set := os.Getenv("LLMGW_PRUNE_BENCH_REAL")
	if set == "" {
		t.Skip("set LLMGW_PRUNE_BENCH_REAL=sizes or 10k to run")
	}
	specs := realSpecs(t, set)
	dir := t.TempDir()
	calls := 0
	for _, sp := range specs {
		calls += sp.calls
	}
	// LLMGW_PRUNE_BENCH_CACHE keeps each built store in a folder, so a rerun skips the build
	// (it is the same store every time: the generator is seeded).
	cache := ""
	if c := os.Getenv("LLMGW_PRUNE_BENCH_CACHE"); c != "" {
		cache = filepath.Join(c, set)
	}
	if cache != "" && fileSize(filepath.Join(cache, dbName)) > 0 {
		if out, err := exec.Command("cp", "-a", cache+"/.", dir).CombinedOutput(); err != nil {
			t.Fatalf("cp: %v\n%s", err, out)
		}
		t.Logf("copied the built store of %d calls from %s", calls, cache)
	} else {
		s, _ := open(t, dir)
		t0 := time.Now()
		buildReal(t, s, specs)
		_ = s.Close()
		t.Logf("built %d sessions, %d calls in %s", len(specs), calls, time.Since(t0).Round(time.Second))
		if cache != "" {
			if out, err := exec.Command("sh", "-c", `mkdir -p "$1" && cp -a "$2/." "$1"`, "sh", cache, dir).CombinedOutput(); err != nil {
				t.Fatalf("cache: %v\n%s", err, out)
			}
		}
	}
	if os.Getenv("LLMGW_PRUNE_BENCH_BUILD_ONLY") != "" {
		return // the store is in the cache; measure in another run, alone on the machine
	}

	// Step 7: take away what it made, then open the store as an upgrade does.
	stripStep(t, dir)
	before := dbSize(t, dir)
	m0 := time.Now()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	opened := time.Since(m0)
	after := dbSize(t, dir)
	db := rawDB(t, dir)
	t.Logf("step 7 on %d calls: Open took %s; database %s -> %s (+%.1f%%); blobs %s",
		calls, opened.Round(time.Millisecond), mib(before), mib(after), 100*float64(after-before)/float64(before),
		mib(dirBlobs(dir)))
	// The preview before the calls are indexed, as a page opened right after the upgrade runs it.
	p0 := time.Now()
	plan, err := s.PlanPrune(t.Context(), cutoff(t, 30))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("preview before indexing: %s; %d calls not indexed yet", time.Since(p0).Round(time.Millisecond), plan.Unindexed)
	// The indexing the gateway runs after start (D27), with capture going on.
	load := startCapture(t, s)
	time.Sleep(100 * time.Millisecond)
	i0 := time.Now()
	indexed, ires, err := s.IndexLegacyForTest(t.Context())
	if err != nil {
		load.stop()
		t.Fatal(err)
	}
	took := time.Since(i0)
	t.Logf("indexing: %d transactions, longest lock %s", ires.Batches, ires.LongestLock.Round(time.Microsecond))
	load.finish(t, dir, "indexing")
	// The live calls written meanwhile grow the database too, so the indexing's share is
	// the pages of its two tables and their indexes (the live calls' rows in them included,
	// which only overstates it).
	var refs int64
	if err := db.QueryRow(`SELECT COALESCE(SUM(pgsize), 0) FROM dbstat WHERE name IN
		('event_content', 'event_content_request', 'content_links', 'content_links_child')`).Scan(&refs); err != nil {
		t.Fatal(err)
	}
	grow := after - before + refs
	t.Logf("indexing %d calls: %s; its tables %s; step 7 and indexing together: +%s (+%.1f%% of %s)", indexed,
		took.Round(time.Millisecond), mib(refs), mib(grow), 100*float64(grow)/float64(before), mib(before))
	t.Logf("rows: %d events, %d event_content, %d content_links, %d content", count(t, db, `SELECT COUNT(*) FROM events`),
		count(t, db, `SELECT COUNT(*) FROM event_content`), count(t, db, `SELECT COUNT(*) FROM content_links`),
		count(t, db, `SELECT COUNT(*) FROM content`))
	var heaviest int
	var heavyKey string
	for _, sp := range specs {
		var n int
		if err := db.QueryRow(`SELECT
			(SELECT COUNT(*) FROM events ev JOIN exchanges e ON ev.request_id = e.request_id
				WHERE e.principal_id = ?1 AND e.client = ?2 AND e.session_key = ?3) +
			(SELECT COUNT(*) FROM event_content ec JOIN exchanges e ON ec.request_id = e.request_id
				WHERE e.principal_id = ?1 AND e.client = ?2 AND e.session_key = ?3) +
			(SELECT COUNT(*) FROM exchanges WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3) +
			(SELECT COUNT(*) FROM hook_events WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3) +
			(SELECT COUNT(*) FROM effects WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3)`,
			core.PrincipalLocal, "client-a", sp.key).Scan(&n); err != nil {
			t.Fatal(err)
		}
		if sp.calls >= 200 || n > heaviest {
			t.Logf("session weight %s (%d calls): %d rows", sp.key, sp.calls, n)
		}
		if n > heaviest {
			heaviest, heavyKey = n, sp.key
		}
	}
	t.Logf("largest session weight: %d rows (%s)", heaviest, heavyKey)

	// The preview, as the page and the CLI run it (the same PlanPrune; the CLI from another process).
	p0 = time.Now()
	plan, err = s.PlanPrune(t.Context(), cutoff(t, 30))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("preview: %s; %d sessions, %d calls, %d hook events, %d effects, %s back to the disk, %s freed inside",
		time.Since(p0).Round(time.Millisecond), plan.Sessions, plan.Exchanges, plan.HookEvents, plan.Effects,
		mib(plan.BlobBytes), mib(plan.InlineBytes))

	// Keep a copy of the store for the cleanup from another process.
	_ = s.Close()
	dirB := t.TempDir()
	if out, err := exec.Command("cp", "-a", dir+"/.", dirB).CombinedOutput(); err != nil {
		t.Fatalf("cp: %v\n%s", err, out)
	}

	// In this process, as the page runs it.
	s, err = store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	load = startCapture(t, s)
	time.Sleep(100 * time.Millisecond)
	res, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{})
	if err != nil {
		load.stop()
		t.Fatal(err)
	}
	logPrune(t, "in-process", res)
	load.finish(t, dir, "in-process")
	_ = s.Close()
	t.Logf("in-process: database %s, blobs %s after", mib(dbSize(t, dir)), mib(dirBlobs(dir)))

	// In another process, as `gateway prune` runs it beside a running gateway.
	s, err = store.Open(dirB, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	load = startCapture(t, s)
	time.Sleep(100 * time.Millisecond)
	out, err := helperCmd(t, dirB).Output()
	if err != nil {
		load.stop()
		t.Fatalf("helper: %v\n%s", err, out)
	}
	var hres store.PruneResult
	if err := json.Unmarshal(lastLine(out), &hres); err != nil {
		t.Fatalf("helper output %q: %v", out, err)
	}
	logPrune(t, "other process", hres)
	load.finish(t, dirB, "other process")
	_ = s.Close()

	// Capture alone on the same store, the baseline for the capture figures above.
	s, err = store.Open(dirB, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	load = startCapture(t, s)
	time.Sleep(15 * time.Second)
	load.finish(t, dirB, "alone (baseline)")
}

// dirBlobs is the size of the blob files under dir.
func dirBlobs(dir string) (n int64) {
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasPrefix(filepath.Base(p), dbName) {
			if fi, e := d.Info(); e == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}
