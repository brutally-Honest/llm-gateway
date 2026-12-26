package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// ContentHash is the key a piece of content is stored under. The effect sensors use it
// to name a copy before it is saved.
func ContentHash(b []byte) string { return hashOf(b) }

// SnapshotRow is one file in a session's last checkpoint. Path "" marks the root
// itself, so a root with no files is kept.
type SnapshotRow struct {
	Root, Path string
	Size       int64
	MtimeNS    int64
	Hash       string // the file's content hash; "" for a root marker
	CopyHash   string // the stored copy's hash; "" when there is none
}

// Checkpoint is what one checkpoint saves: its effects, the copies they point at, and
// the snapshot rows that changed.
type Checkpoint struct {
	Effects []core.Effect
	Copies  [][]byte // stored as content; an effect's AfterHash or BeforeHash names one
	Upserts []SnapshotRow
	Deletes []SnapshotRow // only Root and Path are read
	// ClearRoots are roots whose saved rows are all dropped first, in the same transaction.
	// A baseline written in batches starts with it, so an earlier partial one leaves nothing.
	ClearRoots []string
}

// SaveEffects stores effects, and copies as content, in one transaction.
func (s *Store) SaveEffects(ctx context.Context, effects []core.Effect, copies [][]byte) error {
	return s.SaveCheckpoint(ctx, SessionIdent{}, Checkpoint{Effects: effects, Copies: copies})
}

// SaveCheckpoint stores a checkpoint's effects, its copies and its snapshot rows for
// session in one transaction, so a crash saves either all of it or none (spec 014 AC2).
func (s *Store) SaveCheckpoint(ctx context.Context, session SessionIdent, cp Checkpoint) error {
	items := make([]content, 0, len(cp.Copies))
	for _, c := range cp.Copies {
		items = append(items, content{hash: hashOf(c), data: c})
	}
	return s.counted(s.write(ctx, items, func(tx *sql.Tx) error {
		for _, root := range cp.ClearRoots {
			if err := queueCopies(ctx, tx, `principal_id = ? AND client = ? AND session_key = ? AND root = ?`,
				session.Principal, session.Client, session.Key, root); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM effect_snapshots
				WHERE principal_id = ? AND client = ? AND session_key = ? AND root = ?`,
				session.Principal, session.Client, session.Key, root); err != nil {
				return fmt.Errorf("clear snapshot root: %w", err)
			}
		}
		if err := insertEffects(ctx, tx, cp.Effects); err != nil {
			return err
		}
		for _, r := range cp.Upserts {
			if err := queueCopies(ctx, tx, `principal_id = ? AND client = ? AND session_key = ? AND root = ? AND path = ?
				AND copy_hash IS NOT ?`, session.Principal, session.Client, session.Key, r.Root, r.Path, nullString(r.CopyHash)); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO effect_snapshots
				(principal_id, client, session_key, root, path, size, mtime_ns, hash, copy_hash)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
				session.Principal, session.Client, session.Key, r.Root, r.Path, r.Size, r.MtimeNS,
				nullString(r.Hash), nullString(r.CopyHash))
			if err != nil {
				return fmt.Errorf("upsert snapshot row: %w", err)
			}
		}
		for _, r := range cp.Deletes {
			if err := queueCopies(ctx, tx, `principal_id = ? AND client = ? AND session_key = ? AND root = ? AND path = ?`,
				session.Principal, session.Client, session.Key, r.Root, r.Path); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `DELETE FROM effect_snapshots
				WHERE principal_id = ? AND client = ? AND session_key = ? AND root = ? AND path = ?`,
				session.Principal, session.Client, session.Key, r.Root, r.Path)
			if err != nil {
				return fmt.Errorf("delete snapshot row: %w", err)
			}
		}
		return nil
	}))
}

func insertEffects(ctx context.Context, tx *sql.Tx, effects []core.Effect) error {
	for _, e := range effects {
		var ended sql.NullInt64
		if !e.EndedAt.IsZero() {
			ended = sql.NullInt64{Int64: e.EndedAt.UnixNano(), Valid: true}
		}
		var hookID, port sql.NullInt64
		if e.HookID != 0 {
			hookID = sql.NullInt64{Int64: e.HookID, Valid: true}
		}
		if e.Port != 0 {
			port = sql.NullInt64{Int64: int64(e.Port), Valid: true}
		}
		var size, up, down, from, to sql.NullInt64
		if !e.WindowFrom.IsZero() {
			from = sql.NullInt64{Int64: e.WindowFrom.UnixNano(), Valid: true}
		}
		if !e.WindowTo.IsZero() {
			to = sql.NullInt64{Int64: e.WindowTo.UnixNano(), Valid: true}
		}
		switch e.Kind {
		case core.EffectFileChange:
			size = sql.NullInt64{Int64: e.Size, Valid: true}
		case core.EffectNetConn:
			up = sql.NullInt64{Int64: e.BytesUp, Valid: true}
			down = sql.NullInt64{Int64: e.BytesDown, Valid: true}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO effects (
			principal_id, client, session_key, kind, at, root, path, change, size, mode,
			after_hash, before_hash, hook_id, detail, host, port, via, bytes_up, bytes_down,
			ended_at, outcome, window_from, window_to
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.Principal, e.Client, nullString(e.SessionKey), string(e.Kind), e.At.UnixNano(),
			nullString(e.Root), nullString(e.Path), nullString(string(e.Change)), size, nullString(e.Mode),
			nullString(e.AfterHash), nullString(e.BeforeHash), hookID, nullString(e.Detail),
			nullString(e.Host), port, nullString(e.Via), up, down, ended, nullString(string(e.Outcome)),
			from, to)
		if err != nil {
			return fmt.Errorf("insert effect: %w", err)
		}
	}
	return nil
}

// LoadSnapshot returns a session's saved checkpoint rows; none when it has no snapshot.
func (s *Store) LoadSnapshot(ctx context.Context, session SessionIdent) ([]SnapshotRow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT root, path, COALESCE(size, 0), COALESCE(mtime_ns, 0),
		COALESCE(hash, ''), COALESCE(copy_hash, '') FROM effect_snapshots
		WHERE principal_id = ? AND client = ? AND session_key = ?`,
		session.Principal, session.Client, session.Key)
	if err != nil {
		return nil, fmt.Errorf("store %s: load snapshot: %w", s.path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []SnapshotRow
	for rows.Next() {
		var r SnapshotRow
		if err := rows.Scan(&r.Root, &r.Path, &r.Size, &r.MtimeNS, &r.Hash, &r.CopyHash); err != nil {
			return nil, fmt.Errorf("store %s: load snapshot: %w", s.path, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: load snapshot: %w", s.path, err)
	}
	return out, nil
}

// queueCopies queues, for the next cleanup, the copies named by the snapshot rows matching
// where, which the caller is about to drop or replace: a baseline copy may be named by its
// snapshot row alone, and nothing else would ever check it again (spec 061 review). A
// queued hash only becomes a candidate; the cleanup removes it only if nothing refers to it.
func queueCopies(ctx context.Context, tx *sql.Tx, where string, args ...any) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (
		SELECT copy_hash AS h FROM effect_snapshots WHERE `+where+`)`+queueTail, args...); err != nil {
		return fmt.Errorf("queue snapshot copies: %w", err)
	}
	return nil
}

// DeleteSnapshot drops a session's saved checkpoint.
func (s *Store) DeleteSnapshot(ctx context.Context, session SessionIdent) error {
	return s.write(ctx, nil, func(tx *sql.Tx) error {
		if err := queueCopies(ctx, tx, `principal_id = ? AND client = ? AND session_key = ?`,
			session.Principal, session.Client, session.Key); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM effect_snapshots
			WHERE principal_id = ? AND client = ? AND session_key = ?`,
			session.Principal, session.Client, session.Key)
		return err
	})
}

// SweepSnapshots drops the saved checkpoint of every session with no hook event at or
// after cutoff, and returns how many rows went.
func (s *Store) SweepSnapshots(ctx context.Context, cutoff time.Time) (int64, error) {
	var n int64
	const stale = `NOT EXISTS (
			SELECT 1 FROM hook_events h WHERE h.principal_id = effect_snapshots.principal_id
			AND h.client = effect_snapshots.client AND h.session_key = effect_snapshots.session_key
			AND h.received_at >= ?)`
	err := s.write(ctx, nil, func(tx *sql.Tx) error {
		if err := queueCopies(ctx, tx, stale, cutoff.UnixNano()); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM effect_snapshots WHERE `+stale, cutoff.UnixNano())
		if err != nil {
			return err
		}
		n, err = res.RowsAffected()
		return err
	})
	return n, err
}

// LastHookBefore is the receive time of the session's latest hook event stored before
// the row id beforeID; zero when there is none. The checkpoint runner uses it as a
// window's start when it holds no previous checkpoint (spec 015 AC1, E7).
func (s *Store) LastHookBefore(ctx context.Context, session SessionIdent, beforeID int64) (time.Time, error) {
	var at sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(received_at) FROM hook_events
		WHERE principal_id = ? AND client = ? AND session_key = ? AND id < ? AND `+liveHook("hook_events"),
		session.Principal, session.Client, session.Key, beforeID).Scan(&at)
	if err != nil {
		return time.Time{}, fmt.Errorf("store %s: last hook before: %w", s.path, err)
	}
	if !at.Valid {
		return time.Time{}, nil
	}
	return time.Unix(0, at.Int64), nil
}

// ActiveSession is a session with a recent hook event and no session end since.
type ActiveSession struct {
	SessionIdent
	LastHook time.Time
}

// ActiveSessions returns the sessions with a hook event at or after since and no
// session-end event at or after it.
func (s *Store) ActiveSessions(ctx context.Context, since time.Time) ([]ActiveSession, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT principal_id, client, session_key, MAX(received_at)
		FROM hook_events WHERE session_key IS NOT NULL AND received_at >= ? AND `+liveHook("hook_events")+`
		GROUP BY principal_id, client, session_key
		HAVING SUM(phase = ?) = 0`, since.UnixNano(), string(core.PhaseSessionEnd))
	if err != nil {
		return nil, fmt.Errorf("store %s: active sessions: %w", s.path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []ActiveSession
	for rows.Next() {
		var a ActiveSession
		var last int64
		if err := rows.Scan(&a.Principal, &a.Client, &a.Key, &last); err != nil {
			return nil, fmt.Errorf("store %s: active sessions: %w", s.path, err)
		}
		a.LastHook = time.Unix(0, last)
		out = append(out, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: active sessions: %w", s.path, err)
	}
	return out, nil
}

// EffectRow is one stored effect. A NULL column reads as zero. HookPayload is the
// content hash of the hook event a read effect points at.
type EffectRow struct {
	ID          int64
	Principal   string
	Client      string
	SessionKey  string
	Kind        string
	At          int64 // unix nanoseconds, like hook_events.received_at
	Root        string
	Path        string
	Change      string
	Size        int64
	Mode        string
	AfterHash   string
	BeforeHash  string
	HookID      int64
	HookPayload string
	Detail      string
	Host        string
	Port        int
	Via         string
	BytesUp     int64
	BytesDown   int64
	EndedAt     int64
	Outcome     string
	WindowFrom  int64 // unix ns; 0 when the file change has no window
	WindowTo    int64
}

var effectSelect = `SELECT e.id, e.principal_id, e.client, COALESCE(e.session_key, ''), e.kind, e.at,
	COALESCE(e.root, ''), COALESCE(e.path, ''), COALESCE(e.change, ''), COALESCE(e.size, 0),
	COALESCE(e.mode, ''), COALESCE(e.after_hash, ''), COALESCE(e.before_hash, ''),
	COALESCE(e.hook_id, 0), COALESCE(h.payload_hash, ''), COALESCE(e.detail, ''),
	COALESCE(e.host, ''), COALESCE(e.port, 0), COALESCE(e.via, ''), COALESCE(e.bytes_up, 0),
	COALESCE(e.bytes_down, 0), COALESCE(e.ended_at, 0), COALESCE(e.outcome, ''),
	COALESCE(e.window_from, 0), COALESCE(e.window_to, 0)
FROM effects e LEFT JOIN hook_events h ON h.id = e.hook_id AND ` + liveHookH

func (r *Reader) effects(ctx context.Context, q string, args ...any) ([]EffectRow, error) {
	rows, err := r.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("store %s: effects: %w", r.path, err)
	}
	defer func() { _ = rows.Close() }()
	out := []EffectRow{}
	for rows.Next() {
		var e EffectRow
		if err := rows.Scan(&e.ID, &e.Principal, &e.Client, &e.SessionKey, &e.Kind, &e.At, &e.Root, &e.Path,
			&e.Change, &e.Size, &e.Mode, &e.AfterHash, &e.BeforeHash, &e.HookID, &e.HookPayload, &e.Detail,
			&e.Host, &e.Port, &e.Via, &e.BytesUp, &e.BytesDown, &e.EndedAt, &e.Outcome,
			&e.WindowFrom, &e.WindowTo); err != nil {
			return nil, fmt.Errorf("store %s: effects: %w", r.path, err)
		}
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: effects: %w", r.path, err)
	}
	return out, nil
}

// ListEffects lists up to limit of a session's effects with an id above afterID, in id
// order.
func (c *CtxReader) ListEffects(session SessionIdent, afterID int64, limit int) ([]EffectRow, error) {
	return c.r.effects(c.ctx, effectSelect+` WHERE e.principal_id = ? AND e.client = ? AND e.session_key = ?
		AND e.id > ? AND `+liveEffectE+` ORDER BY e.id LIMIT ?`, session.Principal, session.Client, session.Key, afterID, limit)
}

// ListUnassigned lists up to limit effects with no session, id above afterID, in id
// order.
func (c *CtxReader) ListUnassigned(afterID int64, limit int) ([]EffectRow, error) {
	return c.r.effects(c.ctx, effectSelect+` WHERE e.session_key IS NULL AND e.id > ? ORDER BY e.id LIMIT ?`,
		afterID, limit)
}

// UnassignedConnsBetween lists up to limit connections with no session that started in
// [from, to], in time order: the unassigned connections seen while a session ran.
func (c *CtxReader) UnassignedConnsBetween(from, to int64, limit int) ([]EffectRow, error) {
	return c.r.effects(c.ctx, effectSelect+` WHERE e.session_key IS NULL AND e.kind = 'net_conn'
		AND e.at >= ? AND e.at <= ? ORDER BY e.at, e.id LIMIT ?`, from, to, limit)
}

// SessionEffects lists every effect of a session in id order.
func (c *CtxReader) SessionEffects(session SessionIdent) ([]EffectRow, error) {
	const page = 5000
	var out []EffectRow
	var after int64
	for {
		rows, err := c.ListEffects(session, after, page)
		if err != nil {
			return nil, err
		}
		out = append(out, rows...)
		if len(rows) < page {
			return out, nil
		}
		after = rows[len(rows)-1].ID
	}
}

// Effect reads one effect by id; a missing one is ErrNotFound.
func (c *CtxReader) Effect(id int64) (EffectRow, error) {
	rows, err := c.r.effects(c.ctx, effectSelect+` WHERE e.id = ? AND `+liveEffectE, id)
	if err != nil {
		return EffectRow{}, err
	}
	if len(rows) == 0 {
		return EffectRow{}, fmt.Errorf("store %s: effect %d: %w", c.r.path, id, ErrNotFound)
	}
	return rows[0], nil
}

// EffectTotalsSince counts the effects of sessions from since (unix ns) on: the distinct
// files each session changed, summed over sessions, and the distinct hosts any session
// connected to. Unassigned connections are not counted.
func (c *CtxReader) EffectTotalsSince(since int64) (changed, sites int, err error) {
	err = c.r.db.QueryRowContext(c.ctx, `SELECT
		COUNT(DISTINCT CASE WHEN kind = 'file_change' THEN principal_id || char(31) || client || char(31) || session_key || char(31) || path END),
		COUNT(DISTINCT CASE WHEN kind = 'net_conn' THEN host END)
		FROM effects WHERE session_key IS NOT NULL AND at >= ? AND `+liveEffect("effects"), since).Scan(&changed, &sites)
	if err != nil {
		return 0, 0, fmt.Errorf("store %s: effect totals: %w", c.r.path, err)
	}
	return changed, sites, nil
}

// EffectTotalsOf is EffectTotalsSince for the sessions that in names.
func (c *CtxReader) EffectTotalsOf(since int64, in func(SessionIdent) bool) (changed, sites int, err error) {
	rows, err := c.r.db.QueryContext(c.ctx, `SELECT principal_id, client, session_key,
		CASE WHEN kind = 'net_conn' THEN host END, COUNT(DISTINCT CASE WHEN kind = 'file_change' THEN path END)
		FROM effects WHERE session_key IS NOT NULL AND at >= ? AND `+liveEffect("effects")+`
		GROUP BY 1, 2, 3, 4`, since)
	if err != nil {
		return 0, 0, fmt.Errorf("store %s: effect totals: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	hosts := map[string]bool{}
	for rows.Next() {
		var id SessionIdent
		var host sql.NullString
		var files int
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key, &host, &files); err != nil {
			return 0, 0, fmt.Errorf("store %s: effect totals: %w", c.r.path, err)
		}
		if !in(id) {
			continue
		}
		changed += files
		if host.Valid {
			hosts[host.String] = true
		}
	}
	if err := rows.Err(); err != nil {
		return 0, 0, fmt.Errorf("store %s: effect totals: %w", c.r.path, err)
	}
	return changed, len(hosts), nil
}

// HookSessionsSince lists the sessions that received a hook from since (unix ns) on,
// each once. Hooks with no session are left out.
func (c *CtxReader) HookSessionsSince(since int64) ([]SessionIdent, error) {
	rows, err := c.r.db.QueryContext(c.ctx, `SELECT DISTINCT principal_id, client, session_key
		FROM hook_events WHERE session_key IS NOT NULL AND session_key != '' AND received_at >= ?
		AND `+liveHook("hook_events"), since)
	if err != nil {
		return nil, fmt.Errorf("store %s: hook sessions since: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []SessionIdent
	for rows.Next() {
		var id SessionIdent
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key); err != nil {
			return nil, fmt.Errorf("store %s: hook sessions since: %w", c.r.path, err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: hook sessions since: %w", c.r.path, err)
	}
	return out, nil
}

// HookBucket is one session's hook activity in one whole-hour bucket counted from a start.
type HookBucket struct {
	Session SessionIdent
	Bucket  int
}

// HookSessionsByHour lists, for hook events received from since (unix ns) on, each
// session once per whole-hour bucket (bucket i covers [since + i h, since + (i+1) h)),
// for the first buckets buckets only. Hooks with no session are left out.
func (c *CtxReader) HookSessionsByHour(since int64, buckets int) ([]HookBucket, error) {
	const hourNS = int64(time.Hour)
	rows, err := c.r.db.QueryContext(c.ctx, `SELECT DISTINCT principal_id, client, session_key, (received_at - ?) / ?
		FROM hook_events WHERE session_key IS NOT NULL AND session_key != ''
		AND received_at >= ? AND received_at < ? + ? * ? AND `+liveHook("hook_events"), since, hourNS, since, since, int64(buckets), hourNS)
	if err != nil {
		return nil, fmt.Errorf("store %s: hook sessions by hour: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []HookBucket
	for rows.Next() {
		var h HookBucket
		if err := rows.Scan(&h.Session.Principal, &h.Session.Client, &h.Session.Key, &h.Bucket); err != nil {
			return nil, fmt.Errorf("store %s: hook sessions by hour: %w", c.r.path, err)
		}
		out = append(out, h)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: hook sessions by hour: %w", c.r.path, err)
	}
	return out, nil
}

// UnassignedConnections counts network effects with no session.
func (c *CtxReader) UnassignedConnections() (int, error) {
	var n int
	err := c.r.db.QueryRowContext(c.ctx, `SELECT COUNT(*) FROM effects
		WHERE session_key IS NULL AND kind = 'net_conn'`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store %s: unassigned connections: %w", c.r.path, err)
	}
	return n, nil
}

// UnassignedGroup is the unassigned connections of one client to one host and port:
// how many, the bytes each way and the newest start (unix ns).
type UnassignedGroup struct {
	Client    string
	Host      string
	Port      int
	Count     int
	BytesUp   int64
	BytesDown int64
	Last      int64
}

// UnassignedGroups groups the connections with no session by client, host and port in one
// query. Its counts add up to UnassignedConnections. Order is unspecified.
func (c *CtxReader) UnassignedGroups() ([]UnassignedGroup, error) {
	rows, err := c.r.db.QueryContext(c.ctx, `SELECT client, COALESCE(host, ''), COALESCE(port, 0), COUNT(*),
		COALESCE(SUM(bytes_up), 0), COALESCE(SUM(bytes_down), 0), MAX(at) FROM effects
		WHERE session_key IS NULL AND kind = 'net_conn' GROUP BY client, host, port`)
	if err != nil {
		return nil, fmt.Errorf("store %s: unassigned groups: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	out := []UnassignedGroup{}
	for rows.Next() {
		var g UnassignedGroup
		if err := rows.Scan(&g.Client, &g.Host, &g.Port, &g.Count, &g.BytesUp, &g.BytesDown, &g.Last); err != nil {
			return nil, fmt.Errorf("store %s: unassigned groups: %w", c.r.path, err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: unassigned groups: %w", c.r.path, err)
	}
	return out, nil
}

// ListUnassignedConns lists up to limit unassigned connections to host and port, id above
// afterID, in id order.
func (c *CtxReader) ListUnassignedConns(host string, port int, afterID int64, limit int) ([]EffectRow, error) {
	return c.r.effects(c.ctx, effectSelect+` WHERE e.session_key IS NULL AND e.kind = 'net_conn'
		AND COALESCE(e.host, '') = ? AND COALESCE(e.port, 0) = ? AND e.id > ? ORDER BY e.id LIMIT ?`,
		host, port, afterID, limit)
}

// ListUnassignedFiles lists up to limit unassigned effects that are not connections (file
// changes and reads), id above afterID, in id order.
func (c *CtxReader) ListUnassignedFiles(afterID int64, limit int) ([]EffectRow, error) {
	return c.r.effects(c.ctx, effectSelect+` WHERE e.session_key IS NULL AND e.kind != 'net_conn'
		AND e.id > ? ORDER BY e.id LIMIT ?`, afterID, limit)
}

// UnassignedFiles counts the unassigned effects that are not connections.
func (c *CtxReader) UnassignedFiles() (int, error) {
	var n int
	err := c.r.db.QueryRowContext(c.ctx, `SELECT COUNT(*) FROM effects
		WHERE session_key IS NULL AND kind != 'net_conn'`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store %s: unassigned files: %w", c.r.path, err)
	}
	return n, nil
}

// EffectVersion moves on every effect stored for a session. Comparable.
type EffectVersion struct {
	Count int
	MaxID int64
}

var effectVersionTail = `) SELECT e.principal_id, e.client, e.session_key, COUNT(*), MAX(e.id)
FROM l JOIN effects e ON e.principal_id = l.p AND e.client = l.c AND e.session_key = l.k
WHERE ` + liveEffectE + `
GROUP BY e.principal_id, e.client, e.session_key`

// EffectCount is a session's effect counts for a list page: distinct changed files,
// distinct read paths and distinct sites.
type EffectCount struct {
	Changed, Read, Sites int
}

var effectCountsTail = `) SELECT e.principal_id, e.client, e.session_key,
	COUNT(DISTINCT CASE WHEN e.kind = 'file_change' THEN e.path END),
	COUNT(DISTINCT CASE WHEN e.kind = 'file_read' THEN e.path END),
	COUNT(DISTINCT CASE WHEN e.kind = 'net_conn' THEN e.host END)
FROM l JOIN effects e ON e.principal_id = l.p AND e.client = l.c AND e.session_key = l.k
WHERE ` + liveEffectE + `
GROUP BY e.principal_id, e.client, e.session_key`

// liveEffectE is liveEffect of the alias e the queries above use.
var liveEffectE = liveEffect("e")

// sessionArgs is the bound values of a version query's session list.
func sessionArgs(ids []SessionIdent) []any {
	args := make([]any, 0, 3*len(ids))
	for _, id := range ids {
		args = append(args, id.Principal, id.Client, id.Key)
	}
	return args
}

// EffectVersions reads the effect version of each requested session in one grouped
// query; every requested session has an entry. SessionVersions does not read effects.
func (c *CtxReader) EffectVersions(ids []SessionIdent) (map[SessionIdent]EffectVersion, error) {
	out := make(map[SessionIdent]EffectVersion, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	for _, id := range ids {
		out[id] = EffectVersion{}
	}
	rows, err := c.r.db.QueryContext(c.ctx, versionSQL(effectVersionTail, len(ids)), sessionArgs(ids)...)
	if err != nil {
		return nil, fmt.Errorf("store %s: effect versions: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id SessionIdent
		var v EffectVersion
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key, &v.Count, &v.MaxID); err != nil {
			return nil, fmt.Errorf("store %s: effect versions: %w", c.r.path, err)
		}
		out[id] = v
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: effect versions: %w", c.r.path, err)
	}
	return out, nil
}

// EffectCounts reads the effect counts of each requested session in one grouped
// query; a session with no effects has no entry.
func (c *CtxReader) EffectCounts(ids []SessionIdent) (map[SessionIdent]EffectCount, error) {
	out := make(map[SessionIdent]EffectCount, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := c.r.db.QueryContext(c.ctx, versionSQL(effectCountsTail, len(ids)), sessionArgs(ids)...)
	if err != nil {
		return nil, fmt.Errorf("store %s: effect counts: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id SessionIdent
		var n EffectCount
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key, &n.Changed, &n.Read, &n.Sites); err != nil {
			return nil, fmt.Errorf("store %s: effect counts: %w", c.r.path, err)
		}
		out[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: effect counts: %w", c.r.path, err)
	}
	return out, nil
}
