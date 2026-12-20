package store_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// TestPrune_LargeStoreTimings measures a cleanup on a large made-up store: the step-7
// migration, a content delete with and without the new indexes, the cleanup itself, the
// longest pause a capture sees while it runs, and the disk before and after (spec 061).
// It runs only with LLMGW_PRUNE_BENCH=1 and logs its figures; research.md keeps them.
func TestPrune_LargeStoreTimings(t *testing.T) {
	if os.Getenv("LLMGW_PRUNE_BENCH") == "" {
		t.Skip("set LLMGW_PRUNE_BENCH=1 to run")
	}
	const sessions, calls, hooks, effs = 3000, 15, 5, 5
	dir := t.TempDir()
	s, _ := open(t, dir)
	_ = s.Close()

	db := rawDB(t, dir)
	db.SetMaxOpenConns(1)
	mustExec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q[:min(len(q), 60)], err)
		}
	}
	mustExec(`PRAGMA journal_mode=WAL`)
	start := time.Now()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	ins := func(q string) *sql.Stmt {
		st, err := tx.Prepare(q)
		if err != nil {
			t.Fatal(err)
		}
		return st
	}
	cIns := ins(`INSERT OR IGNORE INTO content (hash, size, location, data) VALUES (?, ?, 'inline', ?)`)
	xIns := ins(`INSERT INTO exchanges (request_id, principal_id, protocol, client, auth, method, path, query,
		request_headers, response_headers, status, started_at, ended_at, stream, request_truncated,
		response_truncated, request_incomplete, client_disconnected, upstream_aborted, request_body,
		response_body, parse, session_key) VALUES (?, 'local', 'test', 'client-a', 'api_key', 'POST', '/v1/x', '',
		'{}', '{}', 200, ?, ?, 0, 0, 0, 0, 0, 0, ?, ?, 'ok', ?)`)
	eIns := ins(`INSERT INTO events (request_id, seq, kind, schema_version, principal_id, partial, content_hash, payload)
		VALUES (?, ?, ?, 1, 'local', 0, ?, ?)`)
	ecIns := ins(`INSERT OR IGNORE INTO event_content (hash, request_id) VALUES (?, ?)`)
	hIns := ins(`INSERT INTO hook_events (seq, principal_id, client, session_key, phase, source_name, tool_name,
		agent_id, agent_type, payload_hash, received_at) VALUES (?, 'local', 'client-a', ?, 'post_tool', 'x', 'Bash', '', '', ?, ?)`)
	fIns := ins(`INSERT INTO effects (principal_id, client, session_key, kind, at, after_hash, ended_at)
		VALUES ('local', 'client-a', ?, 'file_change', ?, ?, ?)`)
	put := func(b []byte) string {
		h := sum(b)
		if _, err := cIns.Exec(h, len(b), b); err != nil {
			t.Fatal(err)
		}
		return h
	}
	exec := func(st *sql.Stmt, args ...any) {
		if _, err := st.Exec(args...); err != nil {
			t.Fatal(err)
		}
	}
	// 20 shared system prompts, named only in payloads, as real ones are.
	var systems []string
	for i := range 20 {
		systems = append(systems, put([]byte(fmt.Sprintf(`[{"type":"text","text":"system %d %s"}]`, i, strings.Repeat("x", 3000)))))
	}
	filler := strings.Repeat("y", 400)
	for si := range sessions {
		age := float64(si % 100) // days ago of the session's last activity: 70% older than 30 days
		key := fmt.Sprintf("s%05d", si)
		base := daysAgo(age + 0.5)
		for ci := range calls {
			id := fmt.Sprintf("%s-%02d", key, ci)
			at := base.Add(time.Duration(ci) * time.Minute)
			req := put([]byte(fmt.Sprintf(`{"req":"%s","f":"%s"}`, id, filler)))
			resp := put([]byte(fmt.Sprintf(`{"resp":"%s","f":"%s"}`, id, filler)))
			block := put([]byte(fmt.Sprintf(`{"type":"text","text":"prompt %s %s"}`, id, filler)))
			msg := put([]byte(fmt.Sprintf(`{"blocks":[{"hash":"%s","type":"text"}],"role":"user"}`, block)))
			sys := systems[si%len(systems)]
			exec(xIns, id, at.UnixNano(), at.Add(time.Second).UnixNano(), req, resp, key)
			exec(eIns, id, 0, "request", nil, fmt.Sprintf(`{"kind":"request","system_hash":"%s"}`, sys))
			exec(eIns, id, 1, "message", msg, fmt.Sprintf(`{"kind":"message","content_hash":"%s","blocks":[{"hash":"%s"}]}`, msg, block))
			exec(eIns, id, 2, "usage", nil, `{"kind":"usage","input_tokens":10}`)
			for _, h := range []string{sys, msg, block} {
				exec(ecIns, h, id)
			}
		}
		for hi := range hooks {
			p := put([]byte(fmt.Sprintf(`{"hook":"%s-%d","f":"%s"}`, key, hi, filler)))
			exec(hIns, hi, key, p, base.Add(time.Duration(hi)*time.Minute).UnixNano())
		}
		for ei := range effs {
			c := put([]byte(fmt.Sprintf("file %s %d %s", key, ei, filler)))
			at := base.Add(time.Duration(ei) * time.Minute)
			exec(fIns, key, at.UnixNano(), c, at.UnixNano())
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	mustExec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	t.Logf("built %d sessions, %d calls in %s", sessions, sessions*calls, time.Since(start).Round(time.Millisecond))

	pages := func() (int64, int64) {
		var pc, ps int64
		_ = db.QueryRow(`PRAGMA page_count`).Scan(&pc)
		_ = db.QueryRow(`PRAGMA page_size`).Scan(&ps)
		return pc, ps
	}
	// Step 7 on this store: drop what it made, run it again, time it and measure its size.
	for _, q := range []string{"DROP INDEX exchanges_request_body", "DROP INDEX exchanges_response_body",
		"DROP INDEX hook_events_input", "DROP INDEX hook_events_payload", "DROP INDEX effects_after",
		"DROP INDEX effects_before", "DROP INDEX effect_snapshots_copy", "DROP TABLE prune_state",
		"DROP TABLE prune_pending", "DROP TABLE prune_marks", "DROP TABLE event_content",
		"DROP TABLE content_links", "VACUUM"} {
		mustExec(q)
	}
	pc0, ps := pages()
	m0 := time.Now()
	mustExec(store.MigrationForTest(7))
	m7 := time.Since(m0)
	pc1, _ := pages()
	t.Logf("step 7 on %d calls: %s, adds %.1f MiB to a %.1f MiB database", sessions*calls,
		m7.Round(time.Millisecond), float64((pc1-pc0)*ps)/(1<<20), float64(pc0*ps)/(1<<20))
	// Step 7 only builds the schema (D27): the calls are indexed after start, below.

	// A content delete's foreign-key check, with and without the step-7 indexes: 50 hashes
	// nothing refers to, deleted in a transaction that is rolled back.
	fkDelete := func() time.Duration {
		for i := range 50 {
			put := []byte(fmt.Sprintf("orphan %d", i))
			mustExec(`INSERT OR IGNORE INTO content (hash, size, location, data) VALUES (?, ?, 'inline', ?)`, sum(put), len(put), put)
		}
		mustExec(`PRAGMA foreign_keys=ON`)
		t0 := time.Now()
		tx, _ := db.Begin()
		for i := range 50 {
			if _, err := tx.Exec(`DELETE FROM content WHERE hash = ?`, sum([]byte(fmt.Sprintf("orphan %d", i)))); err != nil {
				t.Fatal(err)
			}
		}
		d := time.Since(t0)
		_ = tx.Rollback()
		return d
	}
	with := fkDelete()
	for _, q := range []string{"exchanges_request_body", "exchanges_response_body", "hook_events_input",
		"hook_events_payload", "effects_after", "effects_before"} {
		mustExec("DROP INDEX " + q)
	}
	without := fkDelete()
	t.Logf("deleting 50 content rows: %s with the step-7 indexes, %s without (%.1f ms a row)",
		with.Round(time.Microsecond), without.Round(time.Millisecond), float64(without.Microseconds())/50/1000)
	for _, q := range []string{"exchanges_request_body ON exchanges(request_body) WHERE request_body IS NOT NULL",
		"exchanges_response_body ON exchanges(response_body) WHERE response_body IS NOT NULL",
		"hook_events_input ON hook_events(input_hash) WHERE input_hash IS NOT NULL",
		"hook_events_payload ON hook_events(payload_hash)",
		"effects_after ON effects(after_hash) WHERE after_hash IS NOT NULL",
		"effects_before ON effects(before_hash) WHERE before_hash IS NOT NULL"} {
		mustExec("CREATE INDEX " + q)
	}
	mustExec(`PRAGMA wal_checkpoint(TRUNCATE)`)
	_ = db.Close()

	s, _ = open(t, dir)
	i0 := time.Now()
	indexed, err := s.IndexLegacy(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var ec, links int
	_ = rawDB(t, dir).QueryRow(`SELECT (SELECT COUNT(*) FROM event_content), (SELECT COUNT(*) FROM content_links)`).Scan(&ec, &links)
	t.Logf("indexing %d calls stored before the upgrade: %s, %d event_content rows, %d links",
		indexed, time.Since(i0).Round(time.Millisecond), ec, links)
	r := openReader(t, dir)
	before, err := r.WithContext(t.Context()).DiskUsage()
	if err != nil {
		t.Fatal(err)
	}
	plan, err := s.PlanPrune(t.Context(), cutoff(t, 30))
	if err != nil {
		t.Fatal(err)
	}

	// A capture at full speed during the cleanup: one call and its parse after another.
	ctx, stop := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	var longest time.Duration
	var writes int
	var lat []time.Duration
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ctx.Err() == nil; i++ {
			id := fmt.Sprintf("live-%06d", i)
			t0 := time.Now()
			ex := exchange(id, []byte("live "+id), []byte("live response"))
			ex.SessionKey, ex.Client = "live", "client-a"
			ex.Start, ex.End = pruneNow, pruneNow.Add(time.Second)
			if err := s.SaveExchange(context.Background(), ex); err != nil {
				t.Error(err)
				return
			}
			msg := []byte("live message " + id)
			if err := s.SaveParse(context.Background(), id, ex.PrincipalID, core.ParseOK,
				[]core.StoredEvent{{Seq: 0, Kind: core.KindMessage, ContentHash: sum(msg), Payload: []byte(`{}`)}},
				[]core.Content{{Hash: sum(msg), Bytes: msg}}); err != nil {
				t.Error(err)
				return
			}
			d := time.Since(t0)
			longest = max(longest, d)
			lat = append(lat, d)
			writes++
			time.Sleep(time.Until(t0.Add(5 * time.Millisecond))) // about 200 calls a second
		}
	}()
	time.Sleep(100 * time.Millisecond)
	res, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{})
	time.Sleep(100 * time.Millisecond)
	stop()
	wg.Wait()
	if err != nil {
		t.Fatal(err)
	}
	after, err := r.WithContext(t.Context()).DiskUsage()
	if err != nil {
		t.Fatal(err)
	}
	mib := func(n int64) string { return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20)) }
	t.Logf("plan: %d sessions, %d calls, about %s back to the disk and %s freed inside", plan.Sessions, plan.Exchanges, mib(plan.BlobBytes), mib(plan.InlineBytes))
	t.Logf("cleanup: %d sessions, %d calls, %d content rows in %s, %d transactions, longest lock %s (%s)",
		res.Sessions, res.Exchanges, res.Contents, res.Duration.Round(time.Millisecond), res.Batches,
		res.LongestLock.Round(time.Microsecond), res.LongestStep)
	slices.Sort(lat)
	p99 := time.Duration(0)
	if len(lat) > 0 {
		p99 = lat[len(lat)*99/100]
	}
	t.Logf("capture during it (about 200 calls a second): %d calls stored, p99 call+parse %s, longest %s",
		writes, p99.Round(time.Microsecond), longest.Round(time.Microsecond))
	t.Logf("disk before: db %s, wal %s, blobs %s, free %s", mib(before.Database), mib(before.WAL), mib(before.Blobs), mib(before.Free))
	t.Logf("disk after:  db %s, wal %s, blobs %s, free %s (reusable)", mib(after.Database), mib(after.WAL), mib(after.Blobs), mib(after.Free))
	if n := count(t, rawDB(t, dir), `SELECT COUNT(*) FROM exchanges WHERE session_key = 'live'`); n != writes {
		t.Errorf("live calls stored = %d, want %d", n, writes)
	}
}
