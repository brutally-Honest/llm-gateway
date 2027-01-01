package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// SessionSource is a session that did not run in a terminal: where it ran, and what is known
// of the session file its client writes (ADR 0031).
type SessionSource struct {
	Source string // core.SourceApp
	// FirstAt is when its first hook event arrived. Since is the time before which no call of
	// its file is taken: before recording was turned on, or removed by a cleanup.
	FirstAt, Since int64
	ClientVersion  string // the client's own version, as its file says it; "" until it was read
	ReadState      string // one of the Read states
	SeenAt         int64  // when its last hook event arrived
}

// The read states of a session's file.
const (
	ReadPending = ""        // not read yet
	ReadOK      = "ok"      // read, and its lines were understood
	ReadUnknown = "unknown" // read, and its lines were not understood
	ReadRefused = "refused" // not in a folder the gateway may read, or too large
)

// noteSource records in tx that a hook event came from a session that is not in a terminal.
// A new session starts when recording was turned on, or, when that is not known, at the first such
// event this store ever got. It never starts before what a cleanup removed: a terminal session a cleanup removed can go on in the app, and its file
// still has the old calls.
func noteSource(ctx context.Context, tx *sql.Tx, h *HookRecord) error {
	if h.Source == "" || h.Event.SessionKey == "" {
		return nil
	}
	at := h.ReceivedAt.UnixNano()
	var on any
	if !h.RecordingSince.IsZero() {
		on = h.RecordingSince.UnixNano()
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO session_sources
		(principal_id, client, session_key, source, first_at, since, seen_at, rev)
		VALUES (?1, ?2, ?3, ?4, ?5, MAX(
			COALESCE(?6, MIN(?5, COALESCE((SELECT MIN(first_at) FROM session_sources WHERE principal_id = ?1 AND client = ?2), ?5))),
			(SELECT pruned_before FROM prune_state WHERE id = 1)), ?5, 1)
		ON CONFLICT (principal_id, client, session_key) DO UPDATE SET seen_at = MAX(seen_at, excluded.seen_at)`,
		h.PrincipalID, h.Client, h.Event.SessionKey, h.Source, at, on); err != nil {
		return fmt.Errorf("note session source: %w", err)
	}
	return nil
}

// FilePlace is how far a session file was read, and a hash of the bytes before that place,
// by which a file that was replaced is told from one that grew.
type FilePlace struct {
	ReadTo int64
	Mark   string
}

// FileCall is one finished call read from a session file, parsed.
type FileCall struct {
	Exchange *core.Exchange
	Status   core.ParseStatus
	Events   []core.StoredEvent
	Contents []core.Content
	// Began is no later than the call's start; the zero time is the exchange's own Start.
	Began time.Time
}

// FileRead is what one read of a session file found.
type FileRead struct {
	Session SessionIdent
	Agent   string // the subagent whose file it is; "" for the session's own
	Place   FilePlace
	Calls   []FileCall
	// ClientVersion and State are kept as they were when "".
	ClientVersion string
	State         string
	// Again says the file is read from its start although it was read before: it was replaced or
	// cut. What any cleanup so far was asked to remove is then left out.
	Again bool
	// From is when recording was last turned on. A call that began before it is left out: it was
	// made while recording was off. The zero time leaves none out.
	From time.Time
}

// ErrNoSource is a file read for a session no hook event has announced.
var ErrNoSource = errors.New("session has no source")

// sourceSince is the time from which a session's calls are taken.
func sourceSince(ctx context.Context, q rowQuerier, id []any, again bool) (since int64, err error) {
	var pruned int64
	err = q.QueryRowContext(ctx, `SELECT since, COALESCE((SELECT pruned_before FROM prune_state WHERE id = 1), 0)
		FROM session_sources WHERE principal_id = ? AND client = ? AND session_key = ?`, id...).Scan(&since, &pruned)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, ErrNoSource
	}
	if err != nil {
		return 0, fmt.Errorf("read session source: %w", err)
	}
	if again {
		since = max(since, pruned)
	}
	return since, nil
}

// takesCall says whether a call is new, not older than since and not begun before from. It looks
// by the call's own id too: a failed call has no id of the provider.
func takesCall(ctx context.Context, q rowQuerier, c FileCall, since int64, from time.Time) (bool, error) {
	ex := c.Exchange
	began := c.Began
	if began.IsZero() {
		began = ex.Start
	}
	if began.Before(from) {
		return false, nil
	}
	if max(ex.Start.UnixNano(), ex.End.UnixNano()) < since {
		return false, nil
	}
	var there bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM exchanges WHERE request_id = ?1)
		OR EXISTS (SELECT 1 FROM exchanges WHERE principal_id = ?2 AND client = ?3 AND response_id = ?4)`,
		ex.RequestID, ex.PrincipalID, ex.Client, nullString(responseID(c.Events))).Scan(&there); err != nil {
		return false, fmt.Errorf("look for the call: %w", err)
	}
	return !there, nil
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// SaveFileRead stores what a read found and how far it got in one transaction, so a crash
// between the two can neither lose a call nor store it twice. A call is left out when a call
// with the provider's id of its reply is stored already, from the proxy or from a file, or when
// it ended before the session's since: a cleanup raises that under the same write lock. It
// returns the request ids of the calls it stored.
func (s *Store) SaveFileRead(ctx context.Context, r FileRead) (saved []string, err error) {
	id := []any{r.Session.Principal, r.Session.Client, r.Session.Key}
	// What is left out is found before anything is written, so its content never reaches the
	// store; under the write lock it is looked at again.
	since, err := sourceSince(ctx, s.db, id, r.Again)
	if err != nil {
		return nil, s.counted(fmt.Errorf("store %s: %w", s.path, err))
	}
	calls := make([]FileCall, 0, len(r.Calls))
	for _, c := range r.Calls {
		take, err := takesCall(ctx, s.db, c, since, r.From)
		if err != nil {
			return nil, s.counted(fmt.Errorf("store %s: %w", s.path, err))
		}
		if take {
			calls = append(calls, c)
		}
	}
	var items []content
	rows := make([]exchangeInsert, len(calls))
	parsed := make([][]content, len(calls))
	own := make([][]content, len(calls))
	for i, c := range calls {
		from := len(items)
		if rows[i], err = exchangeRow(c.Exchange, &items); err != nil {
			return nil, s.counted(fmt.Errorf("store %s: %w", s.path, err))
		}
		parsed[i] = parsedContent(c.Contents)
		items = append(items, parsed[i]...)
		own[i] = slices.Clone(items[from:])
	}
	err = s.counted(s.write(ctx, items, func(tx *sql.Tx) error {
		saved = saved[:0]
		since, err := sourceSince(ctx, tx, id, r.Again)
		if err != nil {
			return err
		}
		for i, c := range calls {
			ex := c.Exchange
			take, err := takesCall(ctx, tx, c, since, r.From)
			if err != nil {
				return err
			}
			if !take { // stored or cleaned up a moment ago: its content goes with the next cleanup
				for _, it := range own[i] {
					if _, err := tx.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (SELECT ? AS h)`+queueTail, it.hash); err != nil {
						return fmt.Errorf("queue call content: %w", err)
					}
				}
				continue
			}
			if err := rows[i].insert(ctx, tx); err != nil {
				return err
			}
			if err := s.insertParse(ctx, tx, ex.RequestID, ex.PrincipalID, c.Status, c.Events, parsed[i]); err != nil {
				return err
			}
			saved = append(saved, ex.RequestID)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO session_files
			(principal_id, client, session_key, agent_id, read_to, mark, state) VALUES (?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (principal_id, client, session_key, agent_id)
			DO UPDATE SET read_to = excluded.read_to, mark = excluded.mark,
				state = CASE WHEN excluded.state = '' THEN state ELSE excluded.state END`,
			append(id, r.Agent, r.Place.ReadTo, r.Place.Mark, r.State)...); err != nil {
			return fmt.Errorf("keep the place in the session file: %w", err)
		}
		// One file that is not understood, or not read, means calls are missing.
		var state string
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT state FROM session_files
			WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3 AND state <> ''
			ORDER BY CASE state WHEN ?4 THEN 0 WHEN ?5 THEN 1 ELSE 2 END LIMIT 1), '')`,
			append(id, ReadUnknown, ReadRefused)...).Scan(&state); err != nil {
			return fmt.Errorf("read session file states: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE session_sources SET rev = rev + 1,
			client_version = CASE WHEN ?4 = '' THEN client_version ELSE ?4 END,
			read_state = CASE WHEN ?5 = '' THEN read_state ELSE ?5 END
			WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
				AND ((?4 <> '' AND client_version <> ?4) OR (?5 <> '' AND read_state <> ?5))`,
			append(id, r.ClientVersion, state)...); err != nil {
			return fmt.Errorf("update session source: %w", err)
		}
		return nil
	}))
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// FilePlaceOf reads how far a session's file was read: the zero place when it never was.
func (s *Store) FilePlaceOf(ctx context.Context, id SessionIdent, agent string) (FilePlace, error) {
	var p FilePlace
	err := s.db.QueryRowContext(ctx, `SELECT read_to, mark FROM session_files
		WHERE principal_id = ? AND client = ? AND session_key = ? AND agent_id = ?`,
		id.Principal, id.Client, id.Key, agent).Scan(&p.ReadTo, &p.Mark)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return FilePlace{}, fmt.Errorf("store %s: place in the session file: %w", s.path, err)
	}
	return p, nil
}

const sourceColumns = `source, first_at, since, client_version, read_state, seen_at`

// SessionSources reads every session with a source that a reader can still see, by identity.
// The row of a session a cleanup removed stays in the store and is left out here.
func (c *CtxReader) SessionSources() (map[SessionIdent]SessionSource, error) {
	rows, err := c.q().QueryContext(c.ctx, `SELECT principal_id, client, session_key, `+sourceColumns+`
		FROM session_sources ss WHERE EXISTS (SELECT 1 FROM hook_events h WHERE h.principal_id = ss.principal_id
			AND h.client = ss.client AND h.session_key = ss.session_key AND `+liveHookH+`)
		OR EXISTS (SELECT 1 FROM exchanges e WHERE e.principal_id = ss.principal_id
			AND e.client = ss.client AND e.session_key = ss.session_key AND `+liveExchangeE+`)`)
	if err != nil {
		return nil, fmt.Errorf("store %s: session sources: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	out := map[SessionIdent]SessionSource{}
	for rows.Next() {
		var id SessionIdent
		var v SessionSource
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key,
			&v.Source, &v.FirstAt, &v.Since, &v.ClientVersion, &v.ReadState, &v.SeenAt); err != nil {
			return nil, fmt.Errorf("store %s: session sources: %w", c.r.path, err)
		}
		out[id] = v
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: session sources: %w", c.r.path, err)
	}
	return out, nil
}

// SessionSource reads one session's source; ok is false for a session in a terminal.
func (c *CtxReader) SessionSource(id SessionIdent) (v SessionSource, ok bool, err error) {
	err = c.q().QueryRowContext(c.ctx, `SELECT `+sourceColumns+` FROM session_sources
		WHERE principal_id = ? AND client = ? AND session_key = ?`, id.Principal, id.Client, id.Key).
		Scan(&v.Source, &v.FirstAt, &v.Since, &v.ClientVersion, &v.ReadState, &v.SeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return SessionSource{}, false, nil
	}
	if err != nil {
		return SessionSource{}, false, fmt.Errorf("store %s: session source: %w", c.r.path, err)
	}
	return v, true, nil
}

// LastClientVersion is the client version of the session with a source that was used last,
// of those whose file was read; "" when there is none.
func (c *CtxReader) LastClientVersion(client string) (string, error) {
	var v string
	err := c.q().QueryRowContext(c.ctx, `SELECT client_version FROM session_sources
		WHERE client = ? AND client_version <> '' ORDER BY seen_at DESC LIMIT 1`, client).Scan(&v)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("store %s: last client version: %w", c.r.path, err)
	}
	return v, nil
}

// SourceHook is the last hook event of a session that is not in a terminal.
type SourceHook struct {
	Session SessionIdent
	Phase   string
	At      time.Time // when it came
	Payload []byte
}

// maxSourceHooks is how many sessions LastSourceHooks gives.
const maxSourceHooks = 50

// LastSourceHooks are the last hook events of the sessions with a source that were used since a
// time, the latest first: what says which files to read on after a start. One whose payload
// cannot be read is left out.
func (s *Store) LastSourceHooks(ctx context.Context, since time.Time) ([]SourceHook, error) {
	fail := func(err error) ([]SourceHook, error) {
		return nil, fmt.Errorf("store %s: last hooks: %w", s.path, err)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ss.principal_id, ss.client, ss.session_key, h.phase, h.received_at, h.payload_hash
		FROM session_sources ss JOIN hook_events h ON h.id = (SELECT x.id FROM hook_events x
			WHERE x.principal_id = ss.principal_id AND x.client = ss.client AND x.session_key = ss.session_key
			ORDER BY x.received_at DESC, x.seq DESC LIMIT 1)
		WHERE ss.seen_at >= ? ORDER BY ss.seen_at DESC LIMIT ?`, since.UnixNano(), maxSourceHooks)
	if err != nil {
		return fail(err)
	}
	var out []SourceHook
	var hashes []string
	for rows.Next() {
		var h SourceHook
		var hash string
		var at int64
		if err := rows.Scan(&h.Session.Principal, &h.Session.Client, &h.Session.Key, &h.Phase, &at, &hash); err != nil {
			_ = rows.Close()
			return fail(err)
		}
		h.At = time.Unix(0, at)
		out, hashes = append(out, h), append(hashes, hash)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return fail(err)
	}
	// The same read the page uses, on the store's own connection.
	dec, err := zstd.NewReader(nil)
	if err != nil {
		return fail(err)
	}
	defer dec.Close()
	r := &Reader{db: s.db, dir: s.dir, path: s.path, dec: dec}
	kept := out[:0]
	for i, h := range out {
		if h.Payload, err = r.contentCtx(ctx, hashes[i]); err == nil {
			kept = append(kept, h)
		}
	}
	return kept, nil
}
