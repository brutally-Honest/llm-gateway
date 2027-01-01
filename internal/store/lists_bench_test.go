package store_test

import (
	"database/sql"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// The measurements of spec 079, run by hand and never in CI. LLMGW_LISTS_BENCH names a folder
// and LLMGW_LISTS_DO what to do there. The file uses only what the store had before 079, so a
// copy of it in an older tree measures that one.
//
//	seed     writes a store of schema 10 with LLMGW_LISTS_ROWS million event rows (default 4)
//	open     opens it, which upgrades it, and prints each step, the sizes and the most memory
//	record   stores calls in the longest session, each with its whole list
//	read     reads every list of the longest session, as its page does
func TestListsBench(t *testing.T) {
	dir, do := os.Getenv("LLMGW_LISTS_BENCH"), os.Getenv("LLMGW_LISTS_DO")
	if dir == "" {
		t.Skip("a measurement, run by hand")
	}
	switch do {
	case "seed":
		benchSeed(t, dir)
	case "open":
		benchOpen(t, dir)
	case "record":
		benchRecord(t, dir)
	case "read":
		benchRead(t, dir)
	default:
		t.Fatalf("LLMGW_LISTS_DO = %q", do)
	}
}

func benchSeed(t *testing.T, dir string) {
	millions := 4.0
	if v, err := strconv.ParseFloat(os.Getenv("LLMGW_LISTS_ROWS"), 64); err == nil {
		millions = v
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, store.DBName)+"?_pragma=journal_mode(OFF)&_pragma=synchronous(OFF)&_pragma=cache_size(-400000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	run := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%.80s: %v", q, err)
		}
	}
	for n := 1; n <= 10; n++ {
		run(store.MigrationForTest(n))
	}
	run(`PRAGMA user_version = 10`)
	run(`DROP INDEX events_content`) // made at the end, as it is faster
	run(`BEGIN`)
	prep := func(q string) *sql.Stmt {
		st, err := db.Prepare(q)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	call := prep(`INSERT INTO exchanges (request_id, principal_id, protocol, client, auth, method, path, query, request_headers,
		response_headers, status, started_at, ended_at, stream, request_truncated, response_truncated, request_incomplete,
		client_disconnected, upstream_aborted, parse, session_key)
		VALUES (?, 'local', 'anthropic', 'client-a', 'none', 'POST', '/v1/messages', '', '{}', '{}', 200, ?, ?, 1, 0, 0, 0, 0, 0, 'ok', ?)`)
	body := prep(`INSERT OR IGNORE INTO content (hash, size, location, data) VALUES (?, ?, 'inline', ?)`)
	row := prep(`INSERT INTO events (request_id, seq, kind, schema_version, principal_id, source, partial, content_hash, tool_call_id, payload)
		VALUES (?, ?, ?, 1, 'local', ?, 0, ?, ?, ?)`)
	again := prep(`INSERT INTO events SELECT ?1, seq, kind, schema_version, principal_id, source, partial, content_hash, tool_call_id, payload
		FROM events WHERE request_id = ?2 AND seq BETWEEN 1 AND ?3`)
	mark := prep(`INSERT INTO event_content (hash, request_id) VALUES ('', ?)`)
	do := func(st *sql.Stmt, args ...any) {
		if _, err := st.Exec(args...); err != nil {
			t.Fatal(err)
		}
	}
	rng := rand.New(rand.NewPCG(79, 79))
	pad := strings.Repeat("b", 220)
	total := 0
	n := 0
	message := func(id string, seq int, role string, source any, salt string) {
		n++
		text := fmt.Sprintf(`{"text":"%d %s %s"}`, n, salt, strings.Repeat("words ", rng.IntN(150)))
		h := sum([]byte(text))
		do(body, h, len(text), []byte(text))
		do(row, id, seq, "message", source, h, nil, fmt.Sprintf(`{"index":%d,"role":%q,"blocks":[{"type":"text","hash":%q}],"pad":%q}`, seq-1, role, h, pad[:rng.IntN(220)]))
	}
	tool := func(id string, seq int, kind string) {
		n++
		text := fmt.Sprintf(`{"in":"%d"}`, n)
		h := sum([]byte(text))
		do(body, h, len(text), []byte(text))
		do(row, id, seq, kind, "request_history", h, fmt.Sprintf("toolu_%d", n), fmt.Sprintf(`{"name":"Bash","raw_hash":%q,"pad":%q}`, h, pad))
	}
	at := pruneNow.Add(-40 * 24 * time.Hour)
	session := func(key string, calls int) {
		type chain struct {
			id   string
			rows int // of history
		}
		chains := []chain{{}}
		for i := range calls {
			k := 0
			if i%40 > 30 && calls > 100 { // a subagent works for a while
				if i%40 == 31 {
					chains = append(chains, chain{})
				}
				k = len(chains) - 1
			}
			c := &chains[k]
			id := fmt.Sprintf("%016x%016x", rng.Uint64(), rng.Uint64())
			at = at.Add(3 * time.Second)
			do(call, id, at.UnixNano(), at.Add(time.Second).UnixNano(), key)
			do(row, id, 0, "request", nil, nil, nil, `{"model":"m","stream":true}`)
			keep := 0
			if c.rows > 1 { // all but the last message, which had the cache marker
				keep = c.rows - 1
				do(again, id, c.id, keep)
				message(id, c.rows, "user", "request_history", "unmarked")
				keep = c.rows
			}
			message(id, keep+1, "assistant", "request_history", "")
			tool(id, keep+2, "tool_call")
			tool(id, keep+3, "tool_result")
			message(id, keep+4, "user", "request_history", "marked")
			c.id, c.rows = id, keep+4
			message(id, keep+5, "assistant", "response", "")
			do(row, id, keep+6, "usage", nil, nil, nil, `{"input_tokens":1}`)
			do(mark, id)
			total += keep + 7
		}
	}
	want := int(millions * 1e6)
	session("longest", 750)
	for i := 0; total < want*4/5; i++ {
		session(fmt.Sprintf("long%d", i), 380)
	}
	for i := 0; total < want; i++ {
		session(fmt.Sprintf("short%d", i), 30)
	}
	run(`COMMIT`)
	run(`CREATE INDEX events_content ON events(content_hash)`)
	t.Logf("%d rows, %d calls", total, count(t, db, `SELECT COUNT(*) FROM exchanges`))
}

// rss is the most memory the process has had, in MiB; 0 where it is not known.
func rss() int {
	b, _ := os.ReadFile("/proc/self/status")
	for l := range strings.Lines(string(b)) {
		if f := strings.Fields(l); len(f) > 1 && f[0] == "VmHWM:" {
			n, _ := strconv.Atoi(f[1])
			return n / 1024
		}
	}
	return 0
}

func benchSize(dir string) int64 {
	fi, err := os.Stat(filepath.Join(dir, store.DBName))
	if err != nil {
		return 0
	}
	return fi.Size()
}

func benchOpen(t *testing.T, dir string) {
	before, start := benchSize(dir), time.Now()
	s, logs := open(t, dir)
	took := time.Since(start)
	for _, l := range logs.lines(t) {
		t.Logf("%v %v", l["ts"], l["msg"])
	}
	_ = s.Close()
	db := rawDB(t, dir)
	t.Logf("open took %.1f s; file %d MiB, then %d MiB; most memory %d MiB", took.Seconds(), before>>20, benchSize(dir)>>20, rss())
	t.Logf("%d event rows", count(t, db, `SELECT COUNT(*) FROM events`))
}

func longestCalls(t *testing.T, r *store.Reader) []store.RowExchange {
	calls, _, err := r.WithContext(t.Context()).SessionSnapshot("local", "client-a", "longest")
	if err != nil {
		t.Fatal(err)
	}
	return calls
}

func benchRecord(t *testing.T, dir string) {
	s, _ := open(t, dir)
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	calls := longestCalls(t, r)
	// The longest list of the session, resent and grown by two messages a call.
	var list []store.EventRow
	for _, c := range calls[max(0, len(calls)-60):] {
		evs, err := r.Events(c.RequestID)
		if err != nil {
			t.Fatal(err)
		}
		if len(evs) > len(list) {
			list = evs
		}
	}
	var events []core.StoredEvent
	for _, e := range list[:len(list)-2] {
		events = append(events, core.StoredEvent{Seq: e.Seq, Kind: core.EventKind(e.Kind), Source: core.Source(e.Source), Partial: e.Partial,
			ContentHash: e.ContentHash, ToolCallID: e.ToolCallID, Payload: e.Payload})
	}
	var took []time.Duration
	stamp := time.Now().UnixNano()
	at := time.Unix(0, calls[len(calls)-1].StartedAt)
	for i := range 60 {
		id := fmt.Sprintf("bench%d-%d", stamp, i)
		ex := exchange(id, []byte("request "+id), []byte("response "+id))
		at = at.Add(time.Second)
		ex.SessionKey, ex.Client, ex.Start, ex.End = "longest", "client-a", at, at.Add(time.Second)
		if err := s.SaveExchange(t.Context(), ex); err != nil {
			t.Fatal(err)
		}
		var contents []core.Content
		for k := range 2 {
			text := []byte(fmt.Sprintf(`{"text":"%s %d"}`, id, k))
			contents = append(contents, core.Content{Hash: sum(text), Bytes: text})
			events = append(events, core.StoredEvent{Seq: len(events), Kind: core.KindMessage, Source: core.SourceRequestHistory,
				ContentHash: sum(text), Payload: []byte(fmt.Sprintf(`{"blocks":[{"type":"text","hash":%q}]}`, sum(text)))})
		}
		all := append(slices.Clone(events), core.StoredEvent{Seq: len(events), Kind: core.KindUsage, Payload: []byte(`{}`)})
		start := time.Now()
		if err := s.SaveParse(t.Context(), id, "local", core.ParseOK, all, contents); err != nil {
			t.Fatal(err)
		}
		took = append(took, time.Since(start))
	}
	first := took[0]
	slices.Sort(took)
	t.Logf("record a call of %d rows: first %v, median %v, p95 %v, longest %v", len(events), first, took[len(took)/2], took[len(took)*95/100], took[len(took)-1])
}

func benchRead(t *testing.T, dir string) {
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	for round := range 3 {
		start, rows := time.Now(), 0
		for _, c := range longestCalls(t, r) {
			evs, err := r.Events(c.RequestID)
			if err != nil {
				t.Fatal(err)
			}
			rows += len(evs)
		}
		lists := time.Since(start)
		start = time.Now()
		tools, err := r.WithContext(t.Context()).CapturedTools(store.SessionIdent{Principal: "local", Client: "client-a", Key: "longest"})
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("round %d: every list (%d rows) %v; %d tools %v", round, rows, lists, len(tools), time.Since(start))
	}
	runtime.GC()
}
