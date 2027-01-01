package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// Reads for the day's totals, the tool stats and the cost by model (spec 070, lane 2): the hook rows of a range
// that say which tools ran and for how long, the captured tool calls of a session without
// hooks, and the request headers that say which agent sent a call. Every query keeps to rows
// no cleanup has marked (liveHook, liveExchange).

// ToolHook is the few columns of a hook event that the tool stats need.
type ToolHook struct {
	PrincipalID string
	Client      string
	SessionKey  string // "": ungrouped
	ToolUseID   string // "": not one tool call's event
	Phase       string
	ToolName    string
	AgentID     string
	ReceivedAt  int64  // unix nanoseconds
	DurationMS  *int64 // nil: the hook does not say
}

var toolHooksSinceSQL = `SELECT principal_id, client, COALESCE(session_key, ''), COALESCE(tool_use_id, ''),
	phase, tool_name, agent_id, received_at, duration_ms
	FROM hook_events WHERE received_at >= ? AND ` + liveHook("hook_events")

// ToolHooksSince lists every hook event received at or after since (unix ns), in no order.
func (c *CtxReader) ToolHooksSince(since int64) ([]ToolHook, error) {
	rows, err := c.r.db.QueryContext(c.ctx, toolHooksSinceSQL, since)
	if err != nil {
		return nil, fmt.Errorf("store %s: tool hooks: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []ToolHook
	for rows.Next() {
		var h ToolHook
		if err := rows.Scan(&h.PrincipalID, &h.Client, &h.SessionKey, &h.ToolUseID, &h.Phase,
			&h.ToolName, &h.AgentID, &h.ReceivedAt, &h.DurationMS); err != nil {
			return nil, fmt.Errorf("store %s: tool hooks: %w", c.r.path, err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: tool hooks: %w", c.r.path, err)
	}
	return out, nil
}

var callSessionsSinceSQL = `SELECT DISTINCT principal_id, client, session_key FROM exchanges
	WHERE started_at >= ? AND session_key IS NOT NULL AND ` + liveExchange("exchanges")

// CallSessionsSince lists the sessions with an exchange that started at or after since.
func (c *CtxReader) CallSessionsSince(since int64) ([]SessionIdent, error) {
	rows, err := c.r.db.QueryContext(c.ctx, callSessionsSinceSQL, since)
	if err != nil {
		return nil, fmt.Errorf("store %s: call sessions: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []SessionIdent
	for rows.Next() {
		var id SessionIdent
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key); err != nil {
			return nil, fmt.Errorf("store %s: call sessions: %w", c.r.path, err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: call sessions: %w", c.r.path, err)
	}
	return out, nil
}

// The events of many calls in one read. A request has every message of its history among its
// events, so no more of them is read than it takes: the first request event is sought from
// the front of the request's events and the last usage event from the back, the two that the
// totals count (timeline.CallOf), and each is then read by its primary key. A request with no
// usage event is the one case that reads all its events.
var callEventsBetweenSQL = `SELECT e.request_id, ev.seq, ev.kind, ev.partial, ev.payload
	FROM exchanges e CROSS JOIN events ev ON ev.request_id = e.request_id AND ev.seq IN (
		(SELECT a.seq FROM events a WHERE a.request_id = e.request_id AND a.kind = 'request' ORDER BY a.seq LIMIT 1),
		(SELECT b.seq FROM events b WHERE b.request_id = e.request_id AND b.kind = 'usage' ORDER BY b.seq DESC LIMIT 1))
	WHERE e.started_at >= ? AND e.started_at < ? AND ` + liveExchange("e")

// CallEventsBetween is those events of every exchange that started at or after from and before
// to and that want names, by request id, in event order. An exchange with none is absent.
func (c *CtxReader) CallEventsBetween(from, to int64, want func(id []byte) bool) (map[string][]EventRow, error) {
	rows, err := c.r.db.QueryContext(c.ctx, callEventsBetweenSQL, from, to)
	if err != nil {
		return nil, fmt.Errorf("store %s: call events: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]EventRow{}
	var id, payload sql.RawBytes
	for rows.Next() {
		var e EventRow
		if err := rows.Scan(&id, &e.Seq, &e.Kind, &e.Partial, &payload); err != nil {
			return nil, fmt.Errorf("store %s: call events: %w", c.r.path, err)
		}
		if !want(id) {
			continue
		}
		e.RequestID, e.Payload = string(id), json.RawMessage(bytes.Clone(payload))
		out[e.RequestID] = append(out[e.RequestID], e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: call events: %w", c.r.path, err)
	}
	for _, evs := range out {
		slices.SortFunc(evs, func(a, b EventRow) int { return a.Seq - b.Seq })
	}
	return out, nil
}

var headersBetweenSQL = `SELECT request_id, request_headers FROM exchanges
	WHERE started_at >= ? AND started_at < ? AND ` + liveExchange("exchanges")

// EachRequestHeader hands each the stored request headers of every exchange that started at
// or after from and before to and that want names. The headers of the others are not decoded.
func (c *CtxReader) EachRequestHeader(from, to int64, want func(id []byte) bool, each func(id string, h http.Header)) error {
	rows, err := c.r.db.QueryContext(c.ctx, headersBetweenSQL, from, to)
	if err != nil {
		return fmt.Errorf("store %s: request headers: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	var id, raw sql.RawBytes
	var ids []string
	var raws [][]byte
	for rows.Next() {
		if err := rows.Scan(&id, &raw); err != nil {
			return fmt.Errorf("store %s: request headers: %w", c.r.path, err)
		}
		if want(id) {
			ids, raws = append(ids, string(id)), append(raws, bytes.Clone(raw))
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("store %s: request headers: %w", c.r.path, err)
	}
	// decoding is most of the time of this read, so it is spread over the processors
	headers := make([]http.Header, len(raws))
	errs := make([]error, len(raws))
	InParallel(len(raws), func(i int) { errs[i] = json.Unmarshal(raws[i], &headers[i]) })
	for i, h := range headers {
		if errs[i] != nil {
			return fmt.Errorf("store %s: request headers of %s: %w", c.r.path, ids[i], errs[i])
		}
		each(ids[i], h)
	}
	return nil
}

// InParallel calls do(i) for every i below n, spread over the processors, and returns when
// all have returned. do must be safe to call from several goroutines at once.
func InParallel(n int, do func(i int)) {
	var wg sync.WaitGroup
	for part := range slices.Chunk(indexes(n), max(1, n/runtime.GOMAXPROCS(0)+1)) {
		wg.Go(func() {
			for _, i := range part {
				do(i)
			}
		})
	}
	wg.Wait()
}

func indexes(n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = i
	}
	return out
}

// sessionBatch is how many sessions one HookedSessions query names.
const sessionBatch = 300

// hookedSessionsSQL seeks each of n sessions in hook_events_session.
func hookedSessionsSQL(n int) string {
	return `WITH s(p, c, k) AS (VALUES (?, ?, ?)` + strings.Repeat(", (?, ?, ?)", n-1) + `)
		SELECT p, c, k FROM s WHERE EXISTS (SELECT 1 FROM hook_events h
		WHERE h.principal_id = s.p AND h.client = s.c AND h.session_key = s.k AND ` + liveHook("h") + `)`
}

// HookedSessions says which of the sessions have a hook event, of any time.
func (c *CtxReader) HookedSessions(ids []SessionIdent) (map[SessionIdent]bool, error) {
	out := map[SessionIdent]bool{}
	for batch := range slices.Chunk(ids, sessionBatch) {
		if err := c.hookedSessions(batch, out); err != nil {
			return nil, fmt.Errorf("store %s: hooked sessions: %w", c.r.path, err)
		}
	}
	return out, nil
}

func (c *CtxReader) hookedSessions(ids []SessionIdent, out map[SessionIdent]bool) error {
	args := make([]any, 0, 3*len(ids))
	for _, id := range ids {
		args = append(args, id.Principal, id.Client, id.Key)
	}
	rows, err := c.r.db.QueryContext(c.ctx, hookedSessionsSQL(len(ids)), args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id SessionIdent
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key); err != nil {
			return err
		}
		out[id] = true
	}
	return rows.Err()
}

// CapturedTool is one tool call a session's exchanges hold.
type CapturedTool struct {
	ID     string
	Name   string
	Failed bool // a result of it says it is an error
}

// A call and its result are sent again with every later request, so only the first copy of
// each, by its exchange and its place in it, is read. The second part is the rows a call shares
// from another (lists.go).
var capturedToolsSQL = `SELECT tool_call_id, kind, name, is_error FROM (
	SELECT ev.tool_call_id, ev.kind, e.started_at, e.request_id, ev.seq,
		COALESCE(json_extract(ev.payload, '$.name'), '') AS name,
		COALESCE(json_extract(ev.payload, '$.is_error'), 0) AS is_error,
		ROW_NUMBER() OVER (PARTITION BY ev.tool_call_id, ev.kind ORDER BY e.started_at, e.request_id, ev.seq) AS copy
	FROM (SELECT request_id AS id, request_id AS source, 0 AS first, 9223372036854775807 AS last FROM exchanges
			WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
		UNION ALL SELECT s.request_id, s.source, 1, s.up_to FROM exchanges x JOIN event_shares s ON s.request_id = x.request_id
			WHERE x.principal_id = ?1 AND x.client = ?2 AND x.session_key = ?3) l
	CROSS JOIN exchanges e ON e.request_id = l.id
	CROSS JOIN events ev ON ev.request_id = l.source AND ev.seq BETWEEN l.first AND l.last
	WHERE e.principal_id = ?1 AND e.client = ?2 AND e.session_key = ?3 AND ` + liveExchange("e") + `
	AND ev.kind IN ('tool_call', 'tool_result') AND ev.tool_call_id <> ''
) WHERE copy = 1 ORDER BY started_at, request_id, seq`

// CapturedTools lists a session's captured tool calls, each once, in the order first seen.
func (c *CtxReader) CapturedTools(id SessionIdent) ([]CapturedTool, error) {
	rows, err := c.r.db.QueryContext(c.ctx, capturedToolsSQL, id.Principal, id.Client, id.Key)
	if err != nil {
		return nil, fmt.Errorf("store %s: captured tools: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []CapturedTool
	failed := map[string]bool{}
	for rows.Next() {
		var (
			kind string
			t    CapturedTool
		)
		if err := rows.Scan(&t.ID, &kind, &t.Name, &t.Failed); err != nil {
			return nil, fmt.Errorf("store %s: captured tools: %w", c.r.path, err)
		}
		if kind == "tool_result" {
			failed[t.ID] = t.Failed
			continue
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: captured tools: %w", c.r.path, err)
	}
	for i := range out {
		out[i].Failed = failed[out[i].ID]
	}
	return out, nil
}
