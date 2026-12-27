package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// CtxReader is a Reader view whose every query carries ctx, so a cancelled request
// or a timeout abandons the query. It satisfies timeline.Source. Make one per
// request; it holds no state beyond the context.
type CtxReader struct {
	r   *Reader
	ctx context.Context
	// tx, when set, is the read transaction of a Snapshot: the session list reads, the
	// session lookup and the version reads run on it.
	tx *sql.Tx
}

// WithContext returns a view of r whose queries run under ctx.
func (r *Reader) WithContext(ctx context.Context) *CtxReader {
	return &CtxReader{r: r, ctx: ctx}
}

// queryer is what *sql.DB and *sql.Tx share.
type queryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// q is where the session list reads and the version reads run: the snapshot's
// transaction, else the pool.
func (c *CtxReader) q() queryer {
	if c.tx != nil {
		return c.tx
	}
	return c.r.db
}

// Snapshot returns a view whose session list reads (SessionPage and its variants,
// SessionByKey, SessionCount) and SessionVersions all read one state of the store: the
// one the first of them sees, so a version read after a list read never holds a write
// the list did not see (spec 043 review P3: a row's version is a lower bound of what its
// cheap fields show). Call done when finished; it ends the transaction. Other reads
// through the view are unaffected.
func (c *CtxReader) Snapshot() (snap *CtxReader, done func(), err error) {
	tx, err := c.r.db.BeginTx(c.ctx, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("store %s: snapshot: %w", c.r.path, err)
	}
	return &CtxReader{r: c.r, ctx: c.ctx, tx: tx}, func() { _ = tx.Rollback() }, nil
}

// SessionExchanges is Reader.SessionExchanges under the view's context.
func (c *CtxReader) SessionExchanges(principal, client, key string) ([]ExchangeRow, error) {
	return c.r.sessionExchangesCtx(c.ctx, principal, client, key)
}

// Events is Reader.Events under the view's context.
func (c *CtxReader) Events(id string) ([]EventRow, error) { return c.r.eventsCtx(c.ctx, id) }

// Content is Reader.Content under the view's context.
func (c *CtxReader) Content(hash string) ([]byte, error) { return c.r.contentCtx(c.ctx, hash) }

// Exchange is Reader.Exchange under the view's context.
func (c *CtxReader) Exchange(id string) (ExchangeRow, error) { return c.r.exchangeCtx(c.ctx, id) }

// UngroupedSummary is Reader.UngroupedSummary under the view's context.
func (c *CtxReader) UngroupedSummary() (UngroupedRow, error) {
	return c.r.ungroupedSummaryCtx(c.ctx)
}

// HookEvents is Reader.HookEvents under the view's context.
func (c *CtxReader) HookEvents(principal, client, key string) ([]HookRow, error) {
	return c.r.hookEventsCtx(c.ctx, principal, client, key)
}

// UngroupedHookCount is Reader.UngroupedHookCount under the view's context.
func (c *CtxReader) UngroupedHookCount() (int, error) { return c.r.ungroupedHookCountCtx(c.ctx) }

// SessionAfter is the after key of a session page: the sort tuple of the last session
// on that page, its last activity and identity. Sessions after it in SessionRows order
// come next.
type SessionAfter struct {
	Last        int64
	PrincipalID string
	Client      string
	SessionKey  string
}

// UngroupedAfter is the after key of an ungrouped page: the sort tuple of the last
// ungrouped exchange on that page.
type UngroupedAfter struct {
	StartedAt int64
	RequestID string
}

// SessionPage lists up to limit sessions in SessionRows order, strictly after the
// after key (nil: from the start). The full tuple is compared, so sessions that share
// a last activity are neither repeated nor skipped. limit must be positive.
func (c *CtxReader) SessionPage(after *SessionAfter, limit int) ([]SessionRow, error) {
	q, args := sessionSelect, []any{}
	if after != nil {
		q += ` AND (last < ? OR (last = ? AND (principal_id, client, session_key) > (?, ?, ?)))`
		args = append(args, after.Last, after.Last, after.PrincipalID, after.Client, after.SessionKey)
	}
	q += sessionOrder + ` LIMIT ?`
	args = append(args, limit)
	return c.r.sessionsOn(c.q(), c.ctx, q, args...)
}

// SessionsSince lists the sessions with anything at or after since (unix ns), in SessionPage's
// order. A row's last is that of its calls when it has any, so what came after them, a tool's
// hooks or a changed file, is looked up beside it.
func (c *CtxReader) SessionsSince(since int64) ([]SessionRow, error) {
	return c.r.sessionsOn(c.q(), c.ctx, sessionSelect+` AND (last >= ? OR (principal_id, client, session_key) IN (
		SELECT principal_id, client, session_key FROM hook_events h
		WHERE session_key IS NOT NULL AND received_at >= ? AND `+liveHookH+`
		UNION SELECT principal_id, client, session_key FROM effects
		WHERE session_key IS NOT NULL AND at >= ? AND `+liveEffect("effects")+`))`+sessionOrder, since, since, since)
}

// SessionPageAt lists up to limit sessions in SessionRows order after skipping offset
// rows, the same order SessionPage walks. offset must not be negative and limit must be
// positive; an offset at or past the last row gives no rows.
func (c *CtxReader) SessionPageAt(offset, limit int) ([]SessionRow, error) {
	return c.r.sessionsOn(c.q(), c.ctx, sessionSelect+sessionOrder+` LIMIT ? OFFSET ?`, limit, offset)
}

// sessionWindow wraps sessionSelect so every row also carries the count of all sessions,
// computed over the aggregate before any later filter; the aggregate runs once.
var sessionWindow = `SELECT principal_id, client, session_key, first, last, count, hooks_only, end_only, total FROM (
	SELECT *, COUNT(*) OVER () AS total FROM (` + sessionSelect + `)
) WHERE 1 = 1`

// SessionPageTotal is SessionPage and the count of every session (after ignored) from one
// list aggregate. An empty page has no row to carry the count, so the count is then read
// on its own.
func (c *CtxReader) SessionPageTotal(after *SessionAfter, limit int) ([]SessionRow, int, error) {
	q, args := sessionWindow, []any{}
	if after != nil {
		q += ` AND (last < ? OR (last = ? AND (principal_id, client, session_key) > (?, ?, ?)))`
		args = append(args, after.Last, after.Last, after.PrincipalID, after.Client, after.SessionKey)
	}
	q += sessionOrder + ` LIMIT ?`
	args = append(args, limit)
	return c.sessionsTotal(q, args...)
}

// SessionPageAtTotal is SessionPageAt and the count of every session from one list aggregate.
func (c *CtxReader) SessionPageAtTotal(offset, limit int) ([]SessionRow, int, error) {
	return c.sessionsTotal(sessionWindow+sessionOrder+` LIMIT ? OFFSET ?`, limit, offset)
}

func (c *CtxReader) sessionsTotal(q string, args ...any) ([]SessionRow, int, error) {
	rows, err := c.q().QueryContext(c.ctx, q, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("store %s: sessions: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []SessionRow
	total := 0
	for rows.Next() {
		var s SessionRow
		if err := rows.Scan(&s.PrincipalID, &s.Client, &s.SessionKey, &s.First, &s.Last, &s.Count, &s.HooksOnly, &s.EndOnly, &total); err != nil {
			return nil, 0, fmt.Errorf("store %s: sessions: %w", c.r.path, err)
		}
		out = append(out, s)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("store %s: sessions: %w", c.r.path, err)
	}
	if len(out) == 0 {
		total, err = c.SessionCount()
		if err != nil {
			return nil, 0, err
		}
	}
	return out, total, nil
}

// SessionCount counts every session, the rows SessionPage lists.
func (c *CtxReader) SessionCount() (int, error) {
	var n int
	err := c.q().QueryRowContext(c.ctx, `SELECT COUNT(*) FROM (`+sessionSelect+`)`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store %s: session count: %w", c.r.path, err)
	}
	return n, nil
}

// UngroupedPage lists up to limit exchanges with no session key, newest first (ties
// by request ID), strictly after the after key (nil: from the start).
func (c *CtxReader) UngroupedPage(after *UngroupedAfter, limit int) ([]ExchangeRow, error) {
	q, args := `session_key IS NULL`, []any{}
	if after != nil {
		q += ` AND (started_at < ? OR (started_at = ? AND request_id > ?))`
		args = append(args, after.StartedAt, after.StartedAt, after.RequestID)
	}
	q += ` ORDER BY started_at DESC, request_id LIMIT ?`
	args = append(args, limit)
	return c.r.exchanges(c.ctx, q, args...)
}

// SessionByKey reads the one session with this identity, or ErrNotFound.
func (c *CtxReader) SessionByKey(principal, client, key string) (SessionRow, error) {
	rows, err := c.r.sessionsOn(c.q(), c.ctx, sessionSelect+` AND principal_id = ? AND client = ? AND session_key = ?`+sessionOrder,
		principal, client, key)
	if err != nil {
		return SessionRow{}, err
	}
	if len(rows) == 0 {
		return SessionRow{}, fmt.Errorf("store %s: session %s: %w", c.r.path, key, ErrNotFound)
	}
	return rows[0], nil
}

// RowID reads the rowid of the exchange with this request ID, or ErrNotFound.
func (c *CtxReader) RowID(requestID string) (int64, error) {
	var id int64
	err := c.r.db.QueryRowContext(c.ctx, `SELECT rowid FROM exchanges WHERE request_id = ? AND `+liveExchange("exchanges"), requestID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("store %s: exchange %s: %w", c.r.path, requestID, ErrNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("store %s: rowid of %s: %w", c.r.path, requestID, err)
	}
	return id, nil
}

// RowExchange is an exchange with its rowid.
type RowExchange struct {
	RowID int64
	ExchangeRow
}

// SessionSnapshot reads one session's exchanges in timeline order (start, request
// ID) with their row ids, and the highest row id among them, in one read snapshot.
// A session with no exchanges returns none and max 0.
func (c *CtxReader) SessionSnapshot(principal, client, key string) ([]RowExchange, int64, error) {
	tx, err := c.r.db.BeginTx(c.ctx, nil)
	if err != nil {
		return nil, 0, fmt.Errorf("store %s: session snapshot: %w", c.r.path, err)
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(c.ctx, `SELECT rowid, `+exchangeColumns+` FROM exchanges
		WHERE principal_id = ? AND client = ? AND session_key = ? AND `+liveExchange("exchanges")+`
		ORDER BY started_at, request_id`,
		principal, client, key)
	if err != nil {
		return nil, 0, fmt.Errorf("store %s: session snapshot: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	var (
		out []RowExchange
		max int64
	)
	for rows.Next() {
		var id int64
		ex, err := scanExchange(rowIDScanner{rows, &id})
		if err != nil {
			return nil, 0, fmt.Errorf("store %s: session snapshot: %w", c.r.path, err)
		}
		out = append(out, RowExchange{RowID: id, ExchangeRow: ex})
		if id > max {
			max = id
		}
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("store %s: session snapshot: %w", c.r.path, err)
	}
	return out, max, nil
}

// rowIDScanner scans a leading rowid column, then hands the rest to scanExchange.
type rowIDScanner struct {
	rows *sql.Rows
	id   *int64
}

func (s rowIDScanner) Scan(dest ...any) error {
	return s.rows.Scan(append([]any{s.id}, dest...)...)
}

// ExchangesSince lists every exchange that started at or after since (unix
// nanoseconds), grouped or not, in start order (ties by request ID).
func (c *CtxReader) ExchangesSince(since int64) ([]ExchangeRow, error) {
	return c.r.exchanges(c.ctx, `started_at >= ? ORDER BY started_at, request_id`, since)
}
