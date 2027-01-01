package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// ErrNotFound is returned for an exchange the store does not hold.
var ErrNotFound = errors.New("not found")

// ErrContentUnavailable is returned for content the store has a row for but cannot
// read for a permanent reason: its blob file is missing, not permitted, corrupt or the
// wrong size. A transient read failure (EMFILE, EIO...) is a plain error instead.
var ErrContentUnavailable = errors.New("content unavailable")

// SaveExchange stores one captured exchange: its row, and both bodies by the sha256
// of the bytes as captured (a gzip body is hashed as gzip). An empty body is stored
// as no body. One transaction, after the bodies' blobs are written. A body whose blob
// cannot be written still gets its content row; only the blob file is missing, so it
// reads as content unavailable and the call is kept (spec 045 D5, D14).
func (s *Store) SaveExchange(ctx context.Context, ex *core.Exchange) error {
	var items []content
	row, err := exchangeRow(ex, &items)
	if err != nil {
		return s.counted(fmt.Errorf("store %s: %w", s.path, err))
	}
	return s.counted(s.write(ctx, items, func(tx *sql.Tx) error { return row.insert(ctx, tx) }))
}

// exchangeInsert is one exchange ready to be inserted: its headers encoded, its bodies by hash.
type exchangeInsert struct {
	ex               *core.Exchange
	reqH, resH       string
	reqHash, resHash sql.NullString
}

// exchangeRow prepares ex's row and adds its bodies to items.
func exchangeRow(ex *core.Exchange, items *[]content) (exchangeInsert, error) {
	reqH, err := headerJSON(ex.RequestHeader)
	if err != nil {
		return exchangeInsert{}, fmt.Errorf("request headers: %w", err)
	}
	resH, err := headerJSON(ex.ResponseHeader)
	if err != nil {
		return exchangeInsert{}, fmt.Errorf("response headers: %w", err)
	}
	return exchangeInsert{ex: ex, reqH: reqH, resH: resH,
		reqHash: bodyContent(ex.Request, owner{ex.PrincipalID, ex.Client, ex.SessionKey}, items),
		resHash: bodyContent(ex.Response, owner{}, items)}, nil
}

func (r exchangeInsert) insert(ctx context.Context, tx *sql.Tx) error {
	ex := r.ex
	var ttfb sql.NullInt64
	if ex.HasTTFB {
		ttfb = sql.NullInt64{Int64: int64(ex.TTFB), Valid: true}
	}
	origin, caller, parent := ex.Origin, sql.NullString{}, sql.NullString{}
	if origin == "" {
		origin = core.OriginProxy
	}
	if origin != core.OriginProxy { // a proxied call's headers say who sent it
		caller = sql.NullString{String: ex.Caller.ID, Valid: true}
		parent = nullString(ex.Caller.ParentID)
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO exchanges (
		request_id, principal_id, protocol, client, auth, method, path, query,
		request_headers, response_headers, status, started_at, ttfb_ns, ended_at, stream,
		request_truncated, response_truncated, request_incomplete,
		client_disconnected, upstream_aborted, gateway_error, request_body, response_body, session_key,
		origin, caller_agent, caller_parent, request_missing
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ex.RequestID, ex.PrincipalID, ex.Protocol, ex.Client, string(ex.Auth),
		ex.Method, ex.Path, ex.Query, r.reqH, r.resH, ex.Status,
		ex.Start.UnixNano(), ttfb, ex.End.UnixNano(), ex.Stream,
		ex.Request.Truncated, ex.Response.Truncated, ex.RequestIncomplete,
		ex.ClientDisconnected, ex.UpstreamAborted, nullString(ex.GatewayError),
		r.reqHash, r.resHash, nullString(ex.SessionKey),
		string(origin), caller, parent, nullString(ex.RequestMissing))
	if err != nil {
		return fmt.Errorf("insert exchange %s: %w", ex.RequestID, err)
	}
	return nil
}

// SaveParse stores an exchange's parse: its canonical events, the content they refer
// to, and the exchange's parse status. One transaction, after the blobs are on disk.
// An exchange the store does not hold is ErrNotFound.
func (s *Store) SaveParse(ctx context.Context, requestID, principalID string,
	status core.ParseStatus, events []core.StoredEvent, contents []core.Content) error {
	items := parsedContent(contents)
	return s.counted(s.write(ctx, items, func(tx *sql.Tx) error {
		return s.insertParse(ctx, tx, requestID, principalID, status, events, items)
	}))
}

func parsedContent(contents []core.Content) []content {
	items := make([]content, 0, len(contents))
	for _, c := range contents {
		items = append(items, content{hash: c.Hash, data: c.Bytes})
	}
	return items
}

// responseID is the provider's id of the reply among events, "" when there is none.
func responseID(events []core.StoredEvent) string {
	for _, e := range events {
		if e.Kind != core.KindMessage || e.Source != core.SourceResponse {
			continue
		}
		var p struct {
			ID string `json:"response_id"`
		}
		if json.Unmarshal(e.Payload, &p) == nil && p.ID != "" {
			return p.ID
		}
	}
	return ""
}

// insertParse writes an exchange's parse in tx; items is the content its events name. The rows
// of the list that an earlier call of the session has are shared with it (lists.go).
func (s *Store) insertParse(ctx context.Context, tx *sql.Tx, requestID, principalID string,
	status core.ParseStatus, events []core.StoredEvent, items []content) error {
	res, err := tx.ExecContext(ctx,
		`UPDATE exchanges SET parse = ?, response_id = ? WHERE request_id = ?`, string(status), nullString(responseID(events)), requestID)
	if err != nil {
		return fmt.Errorf("set parse of %s: %w", requestID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set parse of %s: %w", requestID, err)
	}
	if n == 0 {
		return fmt.Errorf("exchange %s: %w", requestID, ErrNotFound)
	}
	if len(events) == 0 {
		return nil
	}
	list := make([]listRow, len(events))
	for i, e := range events {
		list[i] = newListRow(e, principalID)
	}
	digests := shareable(list)
	shared, err := s.shareList(ctx, tx, requestID, len(events), digests)
	if err != nil {
		return err
	}
	st, err := tx.PrepareContext(ctx, `INSERT INTO events (
		request_id, seq, kind, schema_version, principal_id, source, partial,
		content_hash, tool_call_id, payload
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return fmt.Errorf("insert events %s: %w", requestID, err)
	}
	defer func() { _ = st.Close() }()
	refs := make([]eventRef, 0, len(events))
	for i, e := range events {
		if r := &list[i]; !shared.takes(e.Seq) {
			if _, err := st.ExecContext(ctx, requestID, r.seq, r.kind, r.version, r.principal,
				r.source, r.partial, r.hash, r.call, r.payload); err != nil {
				return fmt.Errorf("insert event %s/%d: %w", requestID, e.Seq, err)
			}
		}
		refs = append(refs, eventRef{kind: string(e.Kind), hash: e.ContentHash, toolCallID: e.ToolCallID, payload: e.Payload})
	}
	if shared.source == "" && len(digests) > 0 {
		// Replaced, not kept: an earlier try to store this call may have been rolled back.
		s.lists.drop(requestID)
		s.lists.put(requestID, digests)
	}
	// Every hash the parse names, so a cleanup knows this call still uses it (spec 061
	// D25): contents holds each of them, since the canonical form stores every value it
	// names. Most are reached from the events' own columns through content_links; the
	// rest is listed for this call, with the empty-hash row that marks it indexed (D20).
	named := make([]string, 0, len(items))
	for _, it := range items {
		named = append(named, it.hash)
	}
	links, rest := callRefs(refs, named)
	return writeRefs(ctx, tx, requestID, links, rest)
}

// bodyContent adds b to items and returns its hash, or NULL for an empty body. o is the session
// of a request body, and empty for a response body.
func bodyContent(b core.Body, o owner, items *[]content) sql.NullString {
	data := b.Bytes()
	if len(data) == 0 {
		return sql.NullString{}
	}
	h := hashOf(data)
	*items = append(*items, content{hash: h, data: data, owner: o})
	return sql.NullString{String: h, Valid: true}
}

// headerJSON encodes h as {name: [values]}; a nil header is {}.
func headerJSON(h http.Header) (string, error) {
	if h == nil {
		h = http.Header{}
	}
	b, err := json.Marshal(h)
	return string(b), err
}

// nullDuration is d in whole milliseconds; nil is NULL.
func nullDuration(d *time.Duration) sql.NullInt64 {
	if d == nil {
		return sql.NullInt64{}
	}
	return sql.NullInt64{Int64: d.Milliseconds(), Valid: true}
}

func nullString(v string) sql.NullString {
	return sql.NullString{String: v, Valid: v != ""}
}
