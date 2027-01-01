package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// A call's content references (spec 061 D25). Columns name some of the hashes a parse
// refers to: each event's content_hash. The rest are named inside payloads: a message's
// blocks, a tool call's raw value, the request's system prompt and tools. Clients resend
// the whole conversation on every call, so listing every hash per call grows with
// messages × calls. Instead:
//
//   - content_links holds parent → child edges: a message's hash → its block hashes, and a
//     tool_call or tool_result block's hash → the matching event's value and raw hashes.
//     A message's blocks are fixed by its hash, so its links are written once and stay
//     while the parent's content row exists; a cleanup deletes a parent's links in the
//     transaction that deletes the parent, and queues the children.
//   - event_content holds, per call, only the hashes the call names that no column of its
//     events reaches through links: in practice the system prompt and the tools.
//
// Every hash a call names is therefore reachable from one of its own event columns
// through links written no later than the call itself, or listed for the call in
// event_content. A content row is removed only when no column, no event_content row and
// no link from an existing parent names it, so by induction along that path nothing a
// kept call needs is ever removed.
//
// "Its own event columns" includes the rows a call shares from another (lists.go). They are
// rows of a stored call, and that call stays as long as this one shares from it: so such a
// column names its hash at least until this call is deleted, or has its own copy of the row.
// event_content is worked out from the whole list, and holds what the whole list does not reach.

// eventRef is the part of a stored event the references are read from.
type eventRef struct {
	kind       string
	hash       string // the content_hash column
	toolCallID string
	payload    []byte
}

// link is one content_links edge.
type link struct{ parent, child string }

// callRefs splits the hashes a call names (named, which includes every column hash) into
// the links its events imply and the rest, which goes to event_content. A payload that
// does not decode adds no links, so its hashes stay in the rest: an unknown shape costs
// rows, never safety.
func callRefs(evs []eventRef, named []string) (links []link, rest []string) {
	seen := map[link]bool{}
	add := func(p, c string) {
		if p == "" || c == "" || p == c {
			return
		}
		l := link{p, c}
		if !seen[l] {
			seen[l] = true
			links = append(links, l)
		}
	}
	// The hashes of each tool reference block by its tool call id, per block type.
	refs := map[core.BlockType]map[string][]string{core.BlockToolCall: {}, core.BlockToolResult: {}}
	for _, e := range evs {
		switch e.kind {
		case string(core.KindMessage):
			var p struct {
				Blocks []struct {
					Type       core.BlockType `json:"type"`
					Hash       string         `json:"hash"`
					ToolCallID string         `json:"tool_call_id"`
				} `json:"blocks"`
			}
			if e.hash == "" || json.Unmarshal(e.payload, &p) != nil {
				continue
			}
			for _, b := range p.Blocks {
				add(e.hash, b.Hash)
				if byID, ok := refs[b.Type]; ok && b.ToolCallID != "" && b.Hash != "" {
					byID[b.ToolCallID] = append(byID[b.ToolCallID], b.Hash)
				}
			}
		case string(core.KindToolCall), string(core.KindToolResult):
			var p struct {
				Raw string `json:"raw_hash"`
			}
			if json.Unmarshal(e.payload, &p) != nil {
				continue
			}
			block := core.BlockToolCall
			if e.kind == string(core.KindToolResult) {
				block = core.BlockToolResult
			}
			// A reference block stands for the first such event after its message; linking
			// every block with the id is a superset, so never less safe.
			for _, r := range refs[block][e.toolCallID] {
				add(r, e.hash)
				add(r, p.Raw)
			}
		}
	}
	reach := map[string]bool{}
	var queue []string
	for _, e := range evs {
		if e.hash != "" && !reach[e.hash] {
			reach[e.hash] = true
			queue = append(queue, e.hash)
		}
	}
	children := map[string][]string{}
	for _, l := range links {
		children[l.parent] = append(children[l.parent], l.child)
	}
	for len(queue) > 0 {
		h := queue[0]
		queue = queue[1:]
		for _, c := range children[h] {
			if !reach[c] {
				reach[c] = true
				queue = append(queue, c)
			}
		}
	}
	done := map[string]bool{}
	for _, h := range named {
		if h != "" && !reach[h] && !done[h] {
			done[h] = true
			rest = append(rest, h)
		}
	}
	return links, rest
}

// writeRefs stores a call's links, its rest in event_content and the empty-hash row that
// marks it indexed, inside tx.
func writeRefs(ctx context.Context, tx execer, requestID string, links []link, rest []string) error {
	if len(links) > 0 {
		st, err := tx.PrepareContext(ctx, `INSERT OR IGNORE INTO content_links (parent, child) VALUES (?, ?)`)
		if err != nil {
			return fmt.Errorf("content links %s: %w", requestID, err)
		}
		for _, l := range links {
			if _, err := st.ExecContext(ctx, l.parent, l.child); err != nil {
				_ = st.Close()
				return fmt.Errorf("content links %s: %w", requestID, err)
			}
		}
		if err := st.Close(); err != nil {
			return fmt.Errorf("content links %s: %w", requestID, err)
		}
	}
	for _, h := range append(rest, "") {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO event_content (hash, request_id) VALUES (?, ?)`,
			h, requestID); err != nil {
			return fmt.Errorf("event content %s: %w", requestID, err)
		}
	}
	return nil
}

// execer is what *sql.Tx and *sql.Conn share for writeRefs and indexCall.
type execer interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, q string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
	PrepareContext(ctx context.Context, q string) (*sql.Stmt, error)
}

// payloadHashes appends every 64-character lowercase hex string in a JSON value to out:
// for a call stored without its references, everything that may be a hash it names.
// A value read as a hash by mistake only keeps content longer.
func payloadHashes(v any, out []string) []string {
	switch x := v.(type) {
	case string:
		if validHash(x) {
			out = append(out, x)
		}
	case []any:
		for _, e := range x {
			out = payloadHashes(e, out)
		}
	case map[string]any:
		for _, e := range x {
			out = payloadHashes(e, out)
		}
	}
	return out
}

// readCall works out the references of one call stored without them (parsed before step
// 7, or by an older gateway since): the hashes it names are its columns and every
// hash-like string in its payloads. It reads on q, outside the write lock: a parsed call's
// events never change. ok is false when the call has no events (deleted since it was
// listed).
func readCall(ctx context.Context, q execer, requestID string) (links []link, rest []string, ok bool, err error) {
	rows, err := q.QueryContext(ctx, `SELECT kind, COALESCE(content_hash, ''), COALESCE(tool_call_id, ''), payload
		FROM (`+listSQL+`) ORDER BY seq`, requestID)
	if err != nil {
		return nil, nil, false, fmt.Errorf("index %s: %w", requestID, err)
	}
	var evs []eventRef
	var named []string
	for rows.Next() {
		var e eventRef
		var payload string
		if err := rows.Scan(&e.kind, &e.hash, &e.toolCallID, &payload); err != nil {
			_ = rows.Close()
			return nil, nil, false, fmt.Errorf("index %s: %w", requestID, err)
		}
		e.payload = []byte(payload)
		evs = append(evs, e)
		named = append(named, e.hash)
		var v any
		if json.Unmarshal(e.payload, &v) == nil {
			named = payloadHashes(v, named)
		}
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, nil, false, fmt.Errorf("index %s: %w", requestID, err)
	}
	_ = rows.Close()
	if len(evs) == 0 {
		return nil, nil, false, nil
	}
	links, rest = callRefs(evs, named)
	return links, rest, true, nil
}

// writeIndexed writes what readCall worked out, under the write lock, if the call still
// exists and nobody indexed it meanwhile. It reports whether it wrote. A call deleted since
// it was read gets nothing: rows naming its content would keep that content for good.
func writeIndexed(ctx context.Context, tx execer, requestID string, links []link, rest []string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT EXISTS (SELECT 1 FROM exchanges WHERE request_id = ?1)
		AND NOT EXISTS (SELECT 1 FROM event_content WHERE hash = '' AND request_id = ?1)`, requestID)
	if err != nil {
		return false, fmt.Errorf("index %s: %w", requestID, err)
	}
	var todo bool
	if rows.Next() {
		err = rows.Scan(&todo)
	}
	if err == nil {
		err = rows.Err()
	}
	_ = rows.Close()
	if err != nil || !todo {
		return false, err
	}
	return true, writeRefs(ctx, tx, requestID, links, rest)
}

// unindexedSQL lists up to ?3 parsed calls with events and no index marker, with an
// exchange rowid above ?1 and at most ?2. Each call is two primary-key lookups.
const unindexedSQL = `SELECT e.rowid, e.request_id FROM exchanges e
	WHERE e.rowid > ?1 AND e.rowid <= ?2 AND e.parse IS NOT NULL
	AND NOT EXISTS (SELECT 1 FROM event_content ec WHERE ec.hash = '' AND ec.request_id = e.request_id)
	AND EXISTS (SELECT 1 FROM events ev WHERE ev.request_id = e.request_id)
	ORDER BY e.rowid LIMIT ?3`

// legacyBelow reads prune_state.legacy_below.
func legacyBelow(ctx context.Context, q querier) (int64, error) {
	var n int64
	err := q.QueryRowContext(ctx, `SELECT legacy_below FROM prune_state WHERE id = 1`).Scan(&n)
	return n, err
}

// IndexLegacy writes the references of every call parsed before step 7, in short write
// transactions, then clears legacy_below so later runs skip the walk (D27). It is safe to
// run beside capture, a cleanup or another process doing the same: indexing a call twice
// changes nothing. The gateway runs it in the background after it starts; a cleanup runs
// it first. It returns how many calls it indexed.
func (s *Store) IndexLegacy(ctx context.Context) (int, error) {
	return s.indexLegacy(ctx, nil)
}

// indexLegacy is IndexLegacy, adding its transactions and longest lock to res when set.
func (s *Store) indexLegacy(ctx context.Context, res *PruneResult) (int, error) {
	below, err := legacyBelow(ctx, s.db)
	if err != nil {
		return 0, fmt.Errorf("store %s: index: %w", s.path, err)
	}
	if below == 0 {
		return 0, nil
	}
	n, err := s.indexRange(ctx, 0, below, res)
	if err != nil {
		return n, err
	}
	// From here every walk starts at rowid 0, so a call an older gateway writes later
	// is found wherever its rowid falls.
	if _, err := s.pruneTx(ctx, "index", func(c pruneConn) error {
		_, err := c.ExecContext(ctx, `UPDATE prune_state SET legacy_below = 0 WHERE id = 1 AND legacy_below = ?`, below)
		return err
	}); err != nil {
		return n, err
	}
	return n, nil
}

// Unindexed counts the calls whose references are not written yet: parsed before step 7
// and not reached by IndexLegacy so far, or parsed by an older gateway. A cleanup's
// estimate of the space it frees is not reliable while any are left.
func (s *Store) Unindexed(ctx context.Context) (int, error) {
	db, err := s.openRead()
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+unindexedSQL+`)`, 0, int64(1)<<62, -1).Scan(&n); err != nil {
		return 0, fmt.Errorf("store %s: unindexed calls: %w", s.path, err)
	}
	return n, nil
}

// indexBatch is the most calls one read lists for indexing.
var indexBatch = 200

// indexRange indexes every unindexed call with a rowid in (from, to]. It finds them on a
// read-only connection and writes them in transactions bounded by pruneTxBudget, with the
// cleanup's pause between them; indexCall is idempotent, so a call indexed meanwhile by
// someone else costs nothing. res, when not nil, records the transactions and the
// longest lock.
func (s *Store) indexRange(ctx context.Context, from, to int64, res *PruneResult) (int, error) {
	db, err := s.openRead()
	if err != nil {
		return 0, err
	}
	defer func() { _ = db.Close() }()
	type call struct {
		row int64
		id  string
	}
	total := 0
	after := from
	for {
		var calls []call
		rows, err := db.QueryContext(ctx, unindexedSQL, after, to, indexBatch)
		if err != nil {
			return total, fmt.Errorf("store %s: index: %w", s.path, err)
		}
		for rows.Next() {
			var k call
			if err := rows.Scan(&k.row, &k.id); err != nil {
				_ = rows.Close()
				return total, fmt.Errorf("store %s: index: %w", s.path, err)
			}
			calls = append(calls, k)
		}
		err = rows.Err()
		_ = rows.Close()
		if err != nil {
			return total, fmt.Errorf("store %s: index: %w", s.path, err)
		}
		if len(calls) == 0 {
			return total, nil
		}
		type ready struct {
			id    string
			links []link
			rest  []string
		}
		for i := 0; i < len(calls); {
			// Read and work out the next calls' references on the read connection, about one
			// budget's worth: a call deep in a long conversation has thousands of events.
			var todo []ready
			t0 := time.Now()
			for ; i < len(calls) && (len(todo) == 0 || time.Since(t0) < pruneTxBudget); i++ {
				links, rest, ok, err := readCall(ctx, db, calls[i].id)
				if err != nil {
					return total, fmt.Errorf("store %s: %w", s.path, err)
				}
				if ok {
					todo = append(todo, ready{calls[i].id, links, rest})
				}
			}
			// Write them in short transactions.
			for j := 0; j < len(todo); {
				taken, wrote := 0, 0
				held, err := s.pruneTx(ctx, "index", func(c pruneConn) error {
					taken, wrote = 0, 0
					t0 := time.Now()
					for k := j; k < len(todo); k++ {
						if k > j && time.Since(t0) >= pruneTxBudget {
							break
						}
						ok, err := writeIndexed(ctx, c, todo[k].id, todo[k].links, todo[k].rest)
						if err != nil {
							return err
						}
						if ok {
							wrote++
						}
						taken++
					}
					return nil
				})
				if err != nil {
					return total, err
				}
				if res != nil {
					res.Batches++
					if held > res.LongestLock {
						res.LongestLock, res.LongestStep = held, "index"
					}
				}
				j += taken
				total += wrote
				if err := s.yield(ctx, held); err != nil {
					return total, err
				}
			}
		}
		after = calls[len(calls)-1].row
	}
}

// writerWatch is the exchange rowid at or below which every call is parsed and therefore
// indexed by the check that follows it: one below the first call of the last 24 hours not
// parsed yet, else the last call. An unparsed call older than a day was left by a crash and
// is never parsed (a parse follows its call within the same process).
func (s *Store) writerWatch(ctx context.Context) (int64, error) {
	var w int64
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(
		(SELECT MIN(rowid) FROM exchanges WHERE started_at >= ?1 AND parse IS NULL) - 1,
		(SELECT MAX(rowid) FROM exchanges), 0)`, time.Now().Add(-24*time.Hour).UnixNano()).Scan(&w)
	if err != nil {
		return 0, fmt.Errorf("store %s: cleanup: %w", s.path, err)
	}
	return w, nil
}

// olderWriterSQL checks, under the write lock, the calls above watermark ?1: whether one
// was parsed without its index marker (an older gateway wrote it), and the next watermark
// (one below the first of them not parsed yet, else the last). Each content transaction
// reads only the calls stored since the previous one, and those still being parsed.
const olderWriterSQL = `SELECT
	EXISTS (SELECT 1 FROM exchanges e WHERE e.rowid > ?1 AND e.parse IS NOT NULL
		AND NOT EXISTS (SELECT 1 FROM event_content ec WHERE ec.hash = '' AND ec.request_id = e.request_id)
		AND EXISTS (SELECT 1 FROM events ev WHERE ev.request_id = e.request_id)),
	(SELECT COALESCE(MIN(CASE WHEN parse IS NULL THEN rowid END) - 1, MAX(rowid), ?1) FROM exchanges WHERE rowid > ?1)`

// ErrOlderWriter: a parse was stored without its references after step 7, so a gateway
// older than this store's schema still writes to it. A cleanup then could remove content
// that gateway's next calls name, so it refuses until that gateway is restarted.
var ErrOlderWriter = errors.New("an older gateway is still writing to this store: restart the gateway with this version, then run the cleanup again")

// checkOlderWriter indexes every unindexed call: those parsed before step 7 (legacy) and
// those an older gateway parsed since. It returns ErrOlderWriter when there were any of the
// second kind, once they are indexed, so the next run after that gateway's restart goes
// ahead.
func (s *Store) checkOlderWriter(ctx context.Context, res *PruneResult) error {
	if _, err := s.IndexLegacy(ctx); err != nil {
		return err
	}
	below, err := legacyBelow(ctx, s.db)
	if err != nil {
		return fmt.Errorf("store %s: cleanup: %w", s.path, err)
	}
	n, err := s.indexRange(ctx, below, 1<<62, res)
	if err != nil {
		return err
	}
	if n > 0 {
		return ErrOlderWriter
	}
	return nil
}
